package artifacts

import (
	"container/heap"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	maxArtifactsReported       = 20
	maxScanErrors              = 8
	maxScanHints               = 64
	maxScanHintBytes           = 64 * 1024
	maxHintsPerLine            = 64
	maxHintBytesPerLine        = 64 * 1024
	maxHintLength              = 4096
	maxScanErrorBytes          = 64 * 1024
	maxSnapshotArtifactEntries = 4096
	maxSnapshotClassEntries    = 16384
	maxSnapshotCodegenEntries  = 16384
	maxBundleEvidenceMembers   = 64
	maxBundleEvidenceDirs      = 64
	artifactTimeSkew           = time.Second
)

type Artifact struct {
	Kind      string `json:"kind"`
	Path      string `json:"path"`
	SizeBytes int64  `json:"size_bytes"`
}

// ScanMetadata describes a bounded artifact scan. Discovered counts accepted
// candidate events from the filesystem and non-standard hints; the filesystem
// traversal emits each path once. Hints
// under standard roots are classified as duplicates and never add another
// discovery event, so standard-root scan metadata remains an exact unique-path
// count even when a retained candidate is later evicted. Non-standard hints
// share only the bounded retained-path ledger. Reported is the retained top-K
// set and Skipped is Discovered-Reported. HintsTruncated distinguishes a
// bounded direct-API hint input from a reporting-cap truncation.
type ScanMetadata struct {
	Discovered        int      `json:"discovered"`
	Reported          int      `json:"reported"`
	Skipped           int      `json:"skipped"`
	Errors            []string `json:"errors,omitempty"`
	ErrorCount        int      `json:"error_count,omitempty"`
	ErrorBytes        int64    `json:"error_bytes,omitempty"`
	ErrorsTruncated   bool     `json:"errors_truncated,omitempty"`
	HintsTruncated    bool     `json:"hints_truncated,omitempty"`
	SnapshotTruncated bool     `json:"snapshot_truncated,omitempty"`
	Truncated         bool     `json:"truncated"`
}

type GeneratedResult struct {
	Artifacts    []Artifact
	ClassCount   int
	CodegenCount int
	Metadata     ScanMetadata
}

type AvailableResult struct {
	Artifacts []Artifact
	Metadata  ScanMetadata
}

// MergeScanMetadata combines sequential scans while preserving bounded error
// details and every incompleteness signal from both scans.
func MergeScanMetadata(left, right ScanMetadata) ScanMetadata {
	merged := ScanMetadata{
		Discovered:        left.Discovered + right.Discovered,
		Reported:          left.Reported + right.Reported,
		Skipped:           left.Skipped + right.Skipped,
		ErrorCount:        left.ErrorCount + right.ErrorCount,
		HintsTruncated:    left.HintsTruncated || right.HintsTruncated,
		SnapshotTruncated: left.SnapshotTruncated || right.SnapshotTruncated,
	}
	for _, scan := range []ScanMetadata{left, right} {
		for _, scanError := range scan.Errors {
			if len(merged.Errors) >= maxScanErrors || merged.ErrorBytes+int64(len(scanError)) > maxScanErrorBytes {
				merged.ErrorsTruncated = true
				continue
			}
			merged.Errors = append(merged.Errors, scanError)
			merged.ErrorBytes += int64(len(scanError))
		}
	}
	merged.ErrorsTruncated = merged.ErrorsTruncated || left.ErrorsTruncated || right.ErrorsTruncated
	merged.Truncated = left.Truncated || right.Truncated || merged.ErrorsTruncated
	return merged
}

type claimedHint struct {
	path string
	info fs.FileInfo
}

type artifactCollector struct {
	available    *artifactCollector // bounded, scoped fallback for an unchanged build
	linkedBuild  *linkedBuildRoot
	hintRoot     *os.Root
	rootChanged  bool
	artifacts    []Artifact
	projectDir   string
	scope        []string
	coveredHints map[string]bool
	claimedHints []claimedHint
	metadata     ScanMetadata
}

func newArtifactCollector(projectDir string) *artifactCollector {
	return &artifactCollector{
		artifacts:  make([]Artifact, 0, maxArtifactsReported),
		projectDir: projectDir,
	}
}

func newScopedArtifactCollector(projectDir string, prefixes []string) *artifactCollector {
	collector := newArtifactCollector(projectDir)
	for _, prefix := range prefixes {
		prefix = strings.ReplaceAll(strings.TrimSpace(prefix), `\`, "/")
		prefix = filepath.ToSlash(strings.Trim(prefix, "/"))
		if prefix != "" {
			collector.scope = append(collector.scope, prefix)
		}
	}
	return collector
}

func (c *artifactCollector) record(artifact Artifact, changed bool) {
	if changed {
		c.add(artifact)
		c.available = nil
	} else if c.available != nil {
		c.available.add(artifact)
	}
}

func (c *artifactCollector) add(artifact Artifact) bool {
	// Dedupe is bounded to retained top-K entries; discarded candidates are
	// counted but never retained, so the collector state cannot grow with the scan.
	if !c.matchesScope(artifact) {
		// Artifact directories can be pruned even when they are out of scope.
		return true
	}
	for _, retained := range c.artifacts {
		if retained.Path == artifact.Path {
			return false
		}
	}

	c.metadata.Discovered++
	if len(c.artifacts) < maxArtifactsReported {
		c.artifacts = append(c.artifacts, artifact)
		sortArtifacts(c.artifacts)
		return true
	}

	c.metadata.Truncated = true
	if artifactLess(artifact, c.artifacts[maxArtifactsReported-1]) {
		c.artifacts[maxArtifactsReported-1] = artifact
		sortArtifacts(c.artifacts)
	}
	return true
}

func (c *artifactCollector) matchesScope(artifact Artifact) bool {
	if len(c.scope) == 0 {
		return true
	}
	path := filepath.ToSlash(strings.Trim(artifact.Path, "/"))
	for _, prefix := range c.scope {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	return false
}

func (c *artifactCollector) addError(path string, err error) {
	if err == nil {
		return
	}
	c.metadata.ErrorCount++
	if len(c.metadata.Errors) >= maxScanErrors {
		c.metadata.ErrorsTruncated = true
		c.metadata.Truncated = true
		return
	}
	scanError := sanitizeScanErrorText(c.projectDir, err.Error())
	message := relativeScanPath(c.projectDir, path) + ": " + scanError
	if strings.IndexFunc(message, func(r rune) bool { return !strconv.IsPrint(r) }) >= 0 {
		message = strconv.Quote(message)
	}
	if c.metadata.ErrorBytes+int64(len(message)) > maxScanErrorBytes {
		c.metadata.ErrorsTruncated = true
		c.metadata.Truncated = true
		return
	}
	c.metadata.Errors = append(c.metadata.Errors, message)
	c.metadata.ErrorBytes += int64(len(message))
}

// Hints are resolved into a private, bounded slice before the scan.
func (c *artifactCollector) setCoverage(dir string, hints []string, covered bool) {
	if len(hints) == 0 {
		return
	}
	root, err := filepath.Abs(dir)
	if err != nil {
		return
	}
	for i, path := range hints {
		if !pathWithin(root, path) {
			continue
		}
		if covered && len(c.scope) > 0 && filepath.Separator == '\\' {
			rel, _ := filepath.Rel(root, path)
			walked := relativeArtifactPath(c.projectDir, filepath.Join(root, rel))
			if !c.matchesScope(Artifact{Path: walked}) {
				continue
			}
		}
		origPath := path
		if !covered {
			// A direct lookup must stop at the same outer bundle as the walk.
			relative, _ := filepath.Rel(filepath.Dir(root), path)
			// Keep the hint's spelling when Windows matches a different case.
			parent := strings.TrimSuffix(path, relative)
			for part := range strings.SplitSeq(relative, string(filepath.Separator)) {
				parent = filepath.Join(parent, part)
				if _, ok := artifactKind(part, true); ok {
					path = parent
					break
				}
			}
			hints[i] = path
		}
		if c.coveredHints == nil {
			c.coveredHints = make(map[string]bool)
		}
		if origPath != path {
			delete(c.coveredHints, origPath)
		}
		c.coveredHints[path] = covered
	}
}

func (c *artifactCollector) isHintCoveredExact(path string) bool {
	return c.coveredHints[path]
}

func (c *artifactCollector) claimResolvedHint(path string, info fs.FileInfo) bool {
	if !c.canClaimResolvedHint(path, info) {
		return false
	}
	c.claimedHints = append(c.claimedHints, claimedHint{path: path, info: info})
	return true
}

func pathWithin(root, path string) bool {
	// Both paths are clean. Windows compares path components without regard to case.
	if filepath.Separator == '/' && !strings.HasPrefix(path, root) {
		return false
	}
	relative, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return relative == "." || (relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)))
}

func (c *artifactCollector) finish() ScanMetadata {
	sortArtifacts(c.artifacts)
	c.metadata.Reported = len(c.artifacts)
	c.metadata.Skipped = c.metadata.Discovered - c.metadata.Reported
	if c.metadata.Skipped > 0 {
		c.metadata.Truncated = true
	}
	return c.metadata
}

func relativeScanPath(projectDir, path string) string {
	if relative, err := filepath.Rel(projectDir, path); err == nil {
		return filepath.ToSlash(relative)
	}
	return sanitizeScanErrorText(projectDir, filepath.ToSlash(path))
}

func sanitizeScanErrorText(projectDir, text string) string {
	for _, root := range scanPathVariants(projectDir) {
		text = strings.ReplaceAll(text, root, "<project>")
	}
	return text
}

func scanPathVariants(projectDir string) []string {
	if projectDir == "" {
		return nil
	}
	candidates := []string{projectDir, filepath.Clean(projectDir)}
	if absolute, err := filepath.Abs(projectDir); err == nil {
		candidates = append(candidates, absolute, filepath.Clean(absolute))
	}
	variants := make([]string, 0, len(candidates)*2)
	seen := make(map[string]struct{}, len(candidates)*2)
	for _, candidate := range candidates {
		for _, variant := range []string{candidate, filepath.ToSlash(candidate)} {
			if variant == "" {
				continue
			}
			if _, ok := seen[variant]; ok {
				continue
			}
			seen[variant] = struct{}{}
			variants = append(variants, variant)
		}
	}
	return variants
}

type SnapshotEntryMetadata struct {
	partial    bool
	Discovered int
	Retained   int
	Truncated  bool
}

type SnapshotMetadata struct {
	ArtifactEntries SnapshotEntryMetadata
	ClassEntries    SnapshotEntryMetadata
	CodegenEntries  SnapshotEntryMetadata
}

func (m SnapshotMetadata) Truncated() bool {
	return m.ArtifactEntries.Truncated || m.ArtifactEntries.partial || m.ClassEntries.Truncated || m.CodegenEntries.Truncated
}

type Snapshot struct {
	Captured        bool                     `json:"-"`
	ArtifactEntries map[string]SnapshotEntry `json:"-"`
	ClassEntries    map[string]SnapshotEntry `json:"-"`
	CodegenEntries  map[string]SnapshotEntry `json:"-"`
	Metadata        SnapshotMetadata         `json:"-"`
}

type bundleMemberSnapshot struct {
	relPath         string
	modTimeUnixNano int64
	sizeBytes       int64
}

type bundleSnapshotEvidence struct {
	rootModTimeUnixNano int64
	members             []bundleMemberSnapshot
}

type SnapshotEntry struct {
	partial         bool
	ModTimeUnixNano int64  `json:"-"`
	SizeBytes       int64  `json:"-"`
	Kind            string `json:"-"`
	bundle          *bundleSnapshotEvidence
}

type snapshotCandidate struct {
	path  string
	entry SnapshotEntry
}

// snapshotCandidateHeap is a max-heap: its root is the least valuable retained entry.
type snapshotCandidateHeap struct {
	values []snapshotCandidate
	less   func(snapshotCandidate, snapshotCandidate) bool
}

func (h snapshotCandidateHeap) Len() int           { return len(h.values) }
func (h snapshotCandidateHeap) Less(i, j int) bool { return h.less(h.values[j], h.values[i]) }
func (h snapshotCandidateHeap) Swap(i, j int)      { h.values[i], h.values[j] = h.values[j], h.values[i] }
func (h *snapshotCandidateHeap) Push(value any) {
	h.values = append(h.values, value.(snapshotCandidate))
}
func (h *snapshotCandidateHeap) Pop() any {
	last := len(h.values) - 1
	value := h.values[last]
	h.values = h.values[:last]
	return value
}

type snapshotEntryRetainer struct {
	entries  map[string]SnapshotEntry
	metadata *SnapshotEntryMetadata
	max      int
	heap     snapshotCandidateHeap
}

func newSnapshotEntryRetainer(entries map[string]SnapshotEntry, metadata *SnapshotEntryMetadata, max int, less func(snapshotCandidate, snapshotCandidate) bool) *snapshotEntryRetainer {
	return &snapshotEntryRetainer{
		entries: entries, metadata: metadata, max: max,
		heap: snapshotCandidateHeap{less: less},
	}
}

func (r *snapshotEntryRetainer) retain(path string, entry SnapshotEntry) {
	if _, exists := r.entries[path]; exists {
		return
	}
	r.metadata.Discovered++
	candidate := snapshotCandidate{path: path, entry: entry}
	if r.heap.Len() < r.max {
		r.entries[path] = entry
		r.push(candidate)
		r.metadata.Retained++
		return
	}
	r.metadata.Truncated = true
	if !r.heap.less(candidate, r.heap.values[0]) {
		return
	}
	worst := heap.Pop(&r.heap).(snapshotCandidate)
	delete(r.entries, worst.path)
	r.entries[path] = entry
	r.push(candidate)
}

func (r *snapshotEntryRetainer) push(candidate snapshotCandidate) {
	if len(r.heap.values) == cap(r.heap.values) {
		capacity := 8
		if existing := cap(r.heap.values); existing > 0 {
			capacity = existing * 2
		}
		if capacity > r.max {
			capacity = r.max
		}
		values := make([]snapshotCandidate, len(r.heap.values), capacity)
		copy(values, r.heap.values)
		r.heap.values = values
	}
	heap.Push(&r.heap, candidate)
}

func artifactSnapshotCandidateLess(left, right snapshotCandidate) bool {
	return artifactLess(Artifact{Kind: left.entry.Kind, Path: left.path, SizeBytes: left.entry.SizeBytes}, Artifact{Kind: right.entry.Kind, Path: right.path, SizeBytes: right.entry.SizeBytes})
}

func lexicographicSnapshotCandidateLess(left, right snapshotCandidate) bool {
	return left.path < right.path
}

type artifactRoot struct {
	parts []string
}

var (
	rootedArtifactHintPattern   = regexp.MustCompile(`(?i)(?:file://)?(?:(?:[A-Za-z]:[\\/])|/|\./|\.\./)[^"'<>]*?(?:\.apk|\.aab|\.aar|\.jar|\.war|\.ear|\.zip|\.tgz|\.tar\.gz|\.tar|\.framework|\.xcframework|\.klib|\.kexe)(?:[\\/][^\s"'<>:,;]+)*`)
	quotedArtifactHintPattern   = regexp.MustCompile(`(?i)["']([^"']+\.(?:apk|aab|aar|jar|war|ear|zip|tgz|tar\.gz|tar|framework|xcframework|klib|kexe)(?:[\\/][^"']*)?)["']`)
	relativeArtifactHintPattern = regexp.MustCompile(`(?i)(?:\.[\\/]|[A-Za-z0-9_.-]+[\\/])[A-Za-z0-9_ ./\\-]*?\.(?:apk|aab|aar|jar|war|ear|zip|tgz|tar\.gz|tar|framework|xcframework|klib|kexe)(?:[\\/][A-Za-z0-9_ ./\\-]*)?`)
	artifactExtensionPattern    = regexp.MustCompile(`(?i)\.(?:apk|aab|aar|jar|war|ear|zip|tgz|tar\.gz|tar|framework|xcframework|klib|kexe)\b`)
)

var artifactRoots = []artifactRoot{
	{parts: []string{"outputs", "apk"}},
	{parts: []string{"outputs", "bundle"}},
	{parts: []string{"outputs", "aar"}},
	{parts: []string{"libs"}},
	{parts: []string{"distributions"}},
	{parts: []string{"bin"}},
	{parts: []string{"XCFrameworks"}},
}

func Capture(projectDir string) Snapshot {
	snapshot := Snapshot{
		Captured:        true,
		ArtifactEntries: make(map[string]SnapshotEntry),
		ClassEntries:    make(map[string]SnapshotEntry),
		CodegenEntries:  make(map[string]SnapshotEntry),
	}
	var artifactEntries, classEntries, codegenEntries *snapshotEntryRetainer

	_ = filepath.WalkDir(projectDir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if buildDir, ok, skip := buildDirPath(path, entry); ok {
			if artifactEntries == nil {
				artifactEntries = newSnapshotEntryRetainer(snapshot.ArtifactEntries, &snapshot.Metadata.ArtifactEntries, maxSnapshotArtifactEntries, artifactSnapshotCandidateLess)
				classEntries = newSnapshotEntryRetainer(snapshot.ClassEntries, &snapshot.Metadata.ClassEntries, maxSnapshotClassEntries, lexicographicSnapshotCandidateLess)
				codegenEntries = newSnapshotEntryRetainer(snapshot.CodegenEntries, &snapshot.Metadata.CodegenEntries, maxSnapshotCodegenEntries, lexicographicSnapshotCandidateLess)
			}
			captureBuildDir(buildDir, projectDir, artifactEntries, classEntries, codegenEntries)
			if skip {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.IsDir() {
			return nil
		}
		if ShouldSkipDir(entry) {
			return filepath.SkipDir
		}

		return nil
	})

	return snapshot
}

func FindGenerated(projectDir string, startedAt time.Time, snapshot Snapshot, hints []string) ([]Artifact, int, int) {
	result := FindGeneratedWithMetadata(projectDir, startedAt, snapshot, hints)
	return result.Artifacts, result.ClassCount, result.CodegenCount
}

func FindGeneratedWithMetadata(projectDir string, startedAt time.Time, snapshot Snapshot, hints []string) GeneratedResult {
	return findGenerated(projectDir, startedAt, snapshot, hints, newArtifactCollector(projectDir))
}

// FindGeneratedOrAvailable prefers newly generated artifacts even outside the
// requested scope. Only an unchanged build uses the scoped fallback.
func FindGeneratedOrAvailable(projectDir string, startedAt time.Time, snapshot Snapshot, hints, projectPrefixes []string) GeneratedResult {
	collector := newArtifactCollector(projectDir)
	collector.pinHints()
	if collector.hintRoot == nil {
		return GeneratedResult{Metadata: collector.finish()}
	}
	defer collector.closeHints()
	collector.available = collector.fallbackCollector(projectPrefixes)
	result := findGenerated(projectDir, startedAt, snapshot, hints, collector)
	if collector.rootChanged || len(result.Artifacts) != 0 {
		return result
	}
	return collector.withAvailable(result, hints, projectPrefixes)
}

func (c *artifactCollector) fallbackCollector(prefixes []string) *artifactCollector {
	fallback := newScopedArtifactCollector(c.projectDir, prefixes)
	fallback.hintRoot = c.hintRoot
	return fallback
}

func (c *artifactCollector) withAvailable(result GeneratedResult, hints, projectPrefixes []string) GeneratedResult {
	scoped := c.available
	if scoped == nil || result.Metadata.ErrorCount != 0 {
		scoped = c.fallbackCollector(projectPrefixes)
		scoped.collectFallback(hints)
	}
	metadata := scoped.finishScan()
	available := AvailableResult{Artifacts: scoped.artifacts, Metadata: metadata}
	if scoped.rootChanged {
		return rejectedFallback(result.Metadata, available.Metadata)
	}
	// Gradle can remap a project path. An unscoped match is safe only if unique and complete.
	if len(projectPrefixes) > 0 && len(available.Artifacts) == 0 {
		all := c.fallbackCollector(nil)
		all.collectFallback(hints)
		metadata := all.finishScan()
		unscoped := AvailableResult{Artifacts: all.artifacts, Metadata: metadata}
		if all.rootChanged {
			return rejectedFallback(result.Metadata, available.Metadata, unscoped.Metadata)
		}
		if unscoped.Metadata.Discovered == 1 && len(unscoped.Artifacts) == 1 && !unscoped.Metadata.Truncated && unscoped.Metadata.ErrorCount == 0 {
			available = unscoped
		}
	}
	result.Artifacts = available.Artifacts
	result.Metadata = MergeScanMetadata(result.Metadata, available.Metadata)
	return result
}

// A checkout change invalidates output counts, but earlier diagnostics
// still describe what happened during the scan.
func rejectedFallback(earlier, last ScanMetadata, retries ...ScanMetadata) GeneratedResult {
	for _, retry := range retries {
		earlier = MergeScanMetadata(earlier, last)
		last = retry
	}
	// finishScan leaves only the checkout-change error on the rejected scan.
	// Reserve its space first, then restore chronological order.
	metadata := MergeScanMetadata(last, earlier)
	if len(last.Errors) == 1 && len(metadata.Errors) > 1 {
		metadata.Errors = append(metadata.Errors[1:], metadata.Errors[0])
	}
	metadata.Discovered, metadata.Reported, metadata.Skipped = 0, 0, 0
	return GeneratedResult{Metadata: metadata}
}

func findGenerated(projectDir string, startedAt time.Time, snapshot Snapshot, hints []string, collector *artifactCollector) GeneratedResult {
	hints, hintsTruncated := resolveScanHints(projectDir, hints)
	threshold := startedAt.Add(-artifactTimeSkew)
	collector.metadata.HintsTruncated = hintsTruncated
	collector.metadata.SnapshotTruncated = snapshot.Metadata.Truncated()
	collector.metadata.Truncated = hintsTruncated || collector.metadata.SnapshotTruncated
	if collector.hintRoot == nil && len(hints) > 0 {
		collector.pinHints()
		defer collector.closeHints()
	}
	classCount := 0
	codegenCount := 0

	_ = filepath.WalkDir(projectDir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			collector.addError(path, walkErr)
			return nil
		}
		if buildDir, ok, skip := buildDirPath(path, entry); ok {
			scanBuildDir(buildDir, projectDir, threshold, snapshot, collector, hints, &classCount, &codegenCount)
			if skip {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.IsDir() {
			return nil
		}
		if ShouldSkipDir(entry) {
			return filepath.SkipDir
		}

		return nil
	})

	for _, hint := range hints {
		addHintArtifact(hint, projectDir, threshold, snapshot, collector)
	}

	metadata := collector.finishScan()
	if collector.rootChanged {
		return GeneratedResult{Metadata: metadata}
	}
	return GeneratedResult{
		Artifacts:    collector.artifacts,
		ClassCount:   classCount,
		CodegenCount: codegenCount,
		Metadata:     metadata,
	}
}

func FindAvailable(projectDir string, hints []string) []Artifact {
	return FindAvailableWithMetadata(projectDir, hints).Artifacts
}

func FindAvailableWithMetadata(projectDir string, hints []string) AvailableResult {
	return FindAvailableScopedWithMetadata(projectDir, hints, nil)
}

func FindAvailableScopedWithMetadata(projectDir string, hints, projectPrefixes []string) AvailableResult {
	return findAvailable(projectDir, hints, newScopedArtifactCollector(projectDir, projectPrefixes))
}

func findAvailable(projectDir string, hints []string, collector *artifactCollector) AvailableResult {
	hints, hintsTruncated := resolveScanHints(projectDir, hints)
	collector.metadata.HintsTruncated = hintsTruncated
	collector.metadata.Truncated = hintsTruncated
	if collector.hintRoot == nil && len(hints) > 0 {
		collector.pinHints()
		defer collector.closeHints()
	}

	_ = filepath.WalkDir(projectDir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			collector.addError(path, walkErr)
			return nil
		}
		if buildDir, ok, skip := buildDirPath(path, entry); ok {
			scanAvailableBuildDir(buildDir, projectDir, collector, hints)
			if skip {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.IsDir() {
			return nil
		}
		if ShouldSkipDir(entry) {
			return filepath.SkipDir
		}

		return nil
	})

	for _, hint := range hints {
		addAvailableHintArtifact(hint, projectDir, collector)
	}

	metadata := collector.finishScan()
	return AvailableResult{Artifacts: collector.artifacts, Metadata: metadata}
}

func resolveScanHints(projectDir string, hints []string) ([]string, bool) {
	bounded, truncated := boundScanHints(hints)
	resolved := bounded[:0]
	for _, hint := range bounded {
		if path, ok := resolveArtifactHintPath(projectDir, hint); ok {
			resolved = append(resolved, path)
		}
	}
	return resolved, truncated
}

func boundScanHints(hints []string) ([]string, bool) {
	if len(hints) == 0 {
		return nil, false
	}

	bounded := make([]string, 0, minInt(len(hints), maxScanHints))
	seen := make(map[string]struct{}, minInt(len(hints), maxScanHints))
	retainedBytes := 0
	truncated := false
	for _, raw := range hints {
		hint := normalizeArtifactHint(raw)
		if hint == "" {
			continue
		}
		if len(hint) > maxHintLength {
			truncated = true
			continue
		}
		if _, ok := seen[hint]; ok {
			continue
		}
		if len(bounded) >= maxScanHints || retainedBytes+len(hint) > maxScanHintBytes {
			truncated = true
			continue
		}
		hint = strings.Clone(hint)
		seen[hint] = struct{}{}
		bounded = append(bounded, hint)
		retainedBytes += len(hint)
	}
	return bounded, truncated
}

func minInt(left, right int) int {
	if left < right {
		return left
	}
	return right
}

// HintScanMetadata describes a streamed line scan. A zero limit means the
// scanner visits every match without building a match slice; non-zero limits
// bound callback count or candidate bytes and report when more input remains.
type HintScanMetadata struct {
	Parsed      int
	ParsedBytes int
	Truncated   bool
}

type hintMatcher struct {
	pattern *regexp.Regexp
	offset  int
	start   int
	end     int
	done    bool
}

func (m *hintMatcher) advance(text string) {
	if m.done {
		return
	}
	match := m.pattern.FindStringIndex(text[m.offset:])
	if match == nil {
		m.done = true
		return
	}
	m.start = m.offset + match[0]
	m.end = m.offset + match[1]
	m.offset = m.end
}

// ScanHints streams raw candidate matches from one log line. It keeps
// only three regexp positions live, so a large line cannot allocate an
// unbounded FindAll result. Limits are applied before the callback; pass zero
// for both limits when the caller needs complete, allocation-bounded parsing.
func ScanHints(text string, maxCount, maxBytes int, visit func(string)) HintScanMetadata {
	return scanHintCandidates(text, maxCount, maxBytes, visit, true)
}

func scanHintCandidates(text string, maxCount, maxBytes int, visit func(string), includeQuoted bool) HintScanMetadata {
	matchers := []hintMatcher{
		{pattern: rootedArtifactHintPattern},
		{pattern: relativeArtifactHintPattern},
	}
	if includeQuoted {
		matchers = append(matchers, hintMatcher{pattern: quotedArtifactHintPattern})
	}
	for i := range matchers {
		matchers[i].advance(text)
	}

	metadata := HintScanMetadata{}
	lastEnd := -1
	for {
		best := -1
		for i := range matchers {
			if matchers[i].done {
				continue
			}
			if best < 0 || matchers[i].start < matchers[best].start ||
				(matchers[i].start == matchers[best].start && matchers[i].end > matchers[best].end) {
				best = i
			}
		}
		if best < 0 {
			break
		}

		matcher := &matchers[best]
		start, end := matcher.start, matcher.end
		matcher.advance(text)
		if start < lastEnd {
			continue
		}

		if includeQuoted && best == len(matchers)-1 {
			quoted := scanQuotedHintCandidates(text, start, end, maxCount, maxBytes, metadata, visit)
			metadata.Parsed += quoted.Parsed
			metadata.ParsedBytes += quoted.ParsedBytes
			if quoted.Truncated {
				metadata.Truncated = true
				break
			}
			// A quoted match can contain plain matches. They were intentionally
			// consumed above; do not let the broad quote suppress their count.
			lastEnd = end
			continue
		}

		if !acceptHintCandidate(text[start:end], maxCount, maxBytes, &metadata, visit) {
			break
		}
		lastEnd = end
	}
	return metadata
}

func scanQuotedHintCandidates(text string, start, end, maxCount, maxBytes int, current HintScanMetadata, visit func(string)) HintScanMetadata {
	if end-start < 2 {
		return HintScanMetadata{}
	}
	if maxCount > 0 && current.Parsed >= maxCount {
		return HintScanMetadata{Truncated: true}
	}
	if maxBytes > 0 && current.ParsedBytes >= maxBytes {
		return HintScanMetadata{Truncated: true}
	}

	content := text[start+1 : end-1]
	if !hasMultipleArtifactExtensions(content) {
		var metadata HintScanMetadata
		acceptHintCandidate(content, remainingHintCount(maxCount, current.Parsed), remainingHintBytes(maxBytes, current.ParsedBytes), &metadata, visit)
		return metadata
	}

	return scanQuotedMultipleArtifactPaths(content, remainingHintCount(maxCount, current.Parsed), remainingHintBytes(maxBytes, current.ParsedBytes), visit)
}

func scanQuotedMultipleArtifactPaths(text string, maxCount, maxBytes int, visit func(string)) HintScanMetadata {
	metadata := HintScanMetadata{}
	offset := 0
	previousEnd := 0
	first := true
	for {
		match := artifactExtensionPattern.FindStringIndex(text[offset:])
		if match == nil {
			break
		}
		start := offset + match[0]
		end := offset + match[1]
		if !first && !quotedPathBoundary(text[previousEnd:start]) {
			previousEnd = end
			offset = end
			continue
		}
		candidateStart := previousEnd
		if !first {
			candidateStart = quotedPathStart(text, previousEnd, start)
		}
		candidate := strings.TrimSpace(text[candidateStart:end])
		candidate = strings.Trim(candidate, ",;:")
		candidate = strings.TrimSpace(candidate)
		candidate = strings.TrimPrefix(candidate, "and ")
		candidate = strings.TrimSpace(candidate)
		if !acceptHintCandidate(candidate, maxCount, maxBytes, &metadata, visit) {
			break
		}
		previousEnd = end
		offset = end
		first = false
	}
	return metadata
}

func hasMultipleArtifactExtensions(text string) bool {
	first := artifactExtensionPattern.FindStringIndex(text)
	if first == nil {
		return false
	}
	previousEnd := first[1]
	for {
		next := artifactExtensionPattern.FindStringIndex(text[previousEnd:])
		if next == nil {
			return false
		}
		start := previousEnd + next[0]
		if quotedPathBoundary(text[previousEnd:start]) {
			return true
		}
		previousEnd += next[1]
	}
}

func quotedPathBoundary(segment string) bool {
	if segment == "" {
		return false
	}
	if segment[0] == '/' || segment[0] == '\\' {
		return false
	}
	return true
}

func quotedPathStart(text string, start, end int) int {
	if start >= end {
		return start
	}
	if text[start] == '/' || text[start] == '\\' {
		for i := end - 1; i >= start; i-- {
			if strings.ContainsRune(" \t,;:", rune(text[i])) {
				return i + 1
			}
		}
		return start
	}
	for start < end && strings.ContainsRune(" \t,;:", rune(text[start])) {
		start++
	}
	if strings.HasPrefix(text[start:end], "and ") {
		start += len("and ")
	}
	return start
}

func remainingHintCount(maxCount, parsed int) int {
	if maxCount == 0 {
		return 0
	}
	if parsed >= maxCount {
		return 1
	}
	return maxCount - parsed
}

func remainingHintBytes(maxBytes, parsedBytes int) int {
	if maxBytes == 0 {
		return 0
	}
	if parsedBytes >= maxBytes {
		return 1
	}
	return maxBytes - parsedBytes
}

func acceptHintCandidate(raw string, maxCount, maxBytes int, metadata *HintScanMetadata, visit func(string)) bool {
	if maxCount > 0 && metadata.Parsed >= maxCount {
		metadata.Truncated = true
		return false
	}
	candidateBytes := len(raw)
	if maxBytes > 0 && metadata.ParsedBytes+candidateBytes > maxBytes {
		metadata.Truncated = true
		return false
	}
	if visit != nil {
		visit(raw)
	}
	metadata.Parsed++
	metadata.ParsedBytes += candidateBytes
	return true
}

func ExtractHints(text string) []string {
	seen := make(map[string]struct{}, maxHintsPerLine)
	hints := make([]string, 0, maxHintsPerLine)
	ScanHints(text, maxHintsPerLine, maxHintBytesPerLine, func(raw string) {
		addBoundedHint(&hints, seen, raw)
	})
	if len(hints) == 0 {
		return nil
	}
	return hints
}

func addBoundedHint(hints *[]string, seen map[string]struct{}, raw string) {
	if len(raw) > maxHintLength+64 {
		return
	}
	hint := normalizeArtifactHint(raw)
	if hint == "" || len(hint) > maxHintLength {
		return
	}
	if _, ok := seen[hint]; ok {
		return
	}
	hint = strings.Clone(hint)
	seen[hint] = struct{}{}
	*hints = append(*hints, hint)
}

func ShouldSkipDir(entry fs.DirEntry) bool {
	switch entry.Name() {
	case ".git", ".gradle", ".idea", ".vscode", "node_modules", "buildSrc":
		return true
	default:
		return false
	}
}

func buildDirPath(path string, entry fs.DirEntry) (string, bool, bool) {
	if entry.Name() != "build" {
		return "", false, false
	}
	if entry.IsDir() {
		return path, true, true
	}
	if entry.Type()&fs.ModeSymlink == 0 {
		return "", false, false
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return "", false, false
	}
	return path, true, false
}

func captureBuildDir(buildDir, projectDir string, artifacts, classes, codegen *snapshotEntryRetainer) {
	for _, root := range artifactRoots {
		captureArtifactRoot(filepath.Join(append([]string{buildDir}, root.parts...)...), projectDir, artifacts)
	}

	captureMatchingFiles(filepath.Join(buildDir, "classes"), projectDir, classes, func(path string) bool {
		return strings.HasSuffix(strings.ToLower(path), ".class")
	})
	captureMatchingFiles(filepath.Join(buildDir, "tmp", "kotlin-classes"), projectDir, classes, func(path string) bool {
		return strings.HasSuffix(strings.ToLower(path), ".class")
	})
	captureMatchingFiles(filepath.Join(buildDir, "generated"), projectDir, codegen, func(path string) bool {
		return true
	})
}

func scanBuildDir(buildDir, projectDir string, threshold time.Time, snapshot Snapshot, collector *artifactCollector, hints []string, classCount, codegenCount *int) {
	if closeLink := collector.bindBuildLink(buildDir); closeLink != nil {
		defer closeLink()
	}
	for _, root := range artifactRoots {
		scanArtifactRoot(filepath.Join(append([]string{buildDir}, root.parts...)...), projectDir, threshold, snapshot, collector, hints)
	}
	collector.countBuildOutputs(buildDir, threshold, snapshot, classCount, codegenCount)
}

func (c *artifactCollector) countBuildOutputs(buildDir string, threshold time.Time, snapshot Snapshot, classCount, codegenCount *int) {
	classes := func(dir string) int {
		return c.countChangedFiles(dir, threshold, snapshot.Captured, snapshot.Metadata.ClassEntries.Truncated, snapshot.ClassEntries, true)
	}
	*classCount += classes(filepath.Join(buildDir, "classes"))
	*classCount += classes(filepath.Join(buildDir, "tmp", "kotlin-classes"))
	*codegenCount += c.countChangedFiles(filepath.Join(buildDir, "generated"), threshold, snapshot.Captured, snapshot.Metadata.CodegenEntries.Truncated, snapshot.CodegenEntries, false)
}

func scanAvailableBuildDir(buildDir, projectDir string, collector *artifactCollector, hints []string) {
	if closeLink := collector.bindBuildLink(buildDir); closeLink != nil {
		defer closeLink()
	}
	for _, root := range artifactRoots {
		walkArtifactRoot(filepath.Join(append([]string{buildDir}, root.parts...)...), collector, hints, collector.visitAvailable)
	}
}

func captureArtifactRoot(rootDir, projectDir string, retainer *snapshotEntryRetainer) {
	info, err := os.Stat(rootDir)
	if err != nil || !info.IsDir() {
		return
	}

	_ = filepath.WalkDir(rootDir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if entry.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		artifact, state, ok := buildArtifactWithBaseline(path, entry, projectDir, true, nil, nil, filepath.WalkDir)
		if !ok {
			return nil
		}
		if state.partial {
			retainer.metadata.partial = true
		}
		retainer.retain(artifact.Path, state)
		if entry.IsDir() {
			return filepath.SkipDir
		}
		return nil
	})
}

func walkArtifactRoot(rootDir string, collector *artifactCollector, hints []string, visit func(string, fs.DirEntry) error) {
	info, err := os.Stat(rootDir)
	if err != nil {
		if !os.IsNotExist(err) {
			collector.addError(rootDir, err)
		}
		return
	}
	if !info.IsDir() {
		return
	}

	walkArtifactEntries(rootDir, collector, hints, filepath.WalkDir, visit)
}

func walkArtifactEntries(rootDir string, collector *artifactCollector, hints []string, walk func(string, fs.WalkDirFunc) error, visit func(string, fs.DirEntry) error) {
	collector.setCoverage(rootDir, hints, true)
	var partialDirs []string
	_ = walk(rootDir, func(path string, entry fs.DirEntry, walkErr error) error {
		for len(partialDirs) > 0 && !strings.HasPrefix(path, partialDirs[len(partialDirs)-1]) {
			partialDirs = partialDirs[:len(partialDirs)-1]
		}
		if walkErr != nil {
			if len(hints) > 0 {
				partialDirs = append(partialDirs, path+string(filepath.Separator))
			}
			collector.setCoverage(path, hints, false)
			collector.addWalkError(rootDir, path, walkErr)
			return nil
		}
		if entry.Type()&fs.ModeSymlink != 0 {
			// WalkDir skips links. Retry explicit hints through the pinned project.
			collector.setCoverage(path, hints, false)
			return nil
		}
		// WalkDir can still return children after a directory read error.
		if n := len(partialDirs); n > 0 {
			relative := strings.TrimPrefix(path, partialDirs[n-1])
			if !strings.ContainsRune(relative, filepath.Separator) {
				collector.setCoverage(path, hints, true)
			}
		}
		pinned, err := collector.rootedEntry(path, entry)
		if err != nil {
			collector.setCoverage(path, hints, false)
			collector.addError(rootDir, err)
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if pinned != nil {
			defer pinned.hint.close()
			entry = pinned
		}
		err = visit(path, entry)
		if err == filepath.SkipDir && len(hints) > 0 && strings.EqualFold(filepath.Ext(path), ".framework") {
			collector.keepOuterBundle(path, entry, hints)
		}
		return err
	})
}

// A scoped hint can use another spelling of a directory the walk pruned.
// Keep that spelling, but only collapse aliases of the bundle we visited.
func (c *artifactCollector) keepOuterBundle(path string, entry fs.DirEntry, hints []string) {
	for i, hint := range hints {
		if c.isHintCoveredExact(hint) || !strings.EqualFold(filepath.Ext(hint), ".xcframework") {
			continue
		}
		for j := range hint {
			if hint[j] != filepath.Separator || !strings.EqualFold(filepath.Base(hint[:j]), entry.Name()) {
				continue
			}
			parent := hint[:j]
			walked, err := entry.Info()
			if err != nil || !c.sameHintFile(parent, walked) {
				continue
			}
			hints[i] = parent
			if c.matchesScope(Artifact{Path: relativeArtifactPath(c.projectDir, path)}) {
				if c.coveredHints == nil {
					c.coveredHints = make(map[string]bool)
				}
				c.coveredHints[parent] = true
			}
			break
		}
	}
}

func scanArtifactRoot(rootDir, projectDir string, threshold time.Time, snapshot Snapshot, collector *artifactCollector, hints []string) {
	walkArtifactRoot(rootDir, collector, hints, func(path string, entry fs.DirEntry) error {
		if entry.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		var baseline *bundleSnapshotEvidence
		if entry.IsDir() && snapshot.Captured {
			baseline = snapshot.ArtifactEntries[relativeArtifactPath(projectDir, path)].bundle
		}
		artifact, state, ok := buildArtifactWithBaseline(path, entry, projectDir, false, baseline, collector.addError, filepath.WalkDir)
		if !ok {
			return nil
		}
		changed := shouldReportState(artifact.Path, state, threshold, snapshot.Captured, snapshot.Metadata.ArtifactEntries.Truncated, snapshot.ArtifactEntries)
		collector.record(artifact, changed)
		if entry.IsDir() {
			// Capture records the whole bundle, including its nested outputs, as one artifact.
			return filepath.SkipDir
		}
		return nil
	})
}

func captureMatchingFiles(rootDir, projectDir string, retainer *snapshotEntryRetainer, match func(path string) bool) {
	info, err := os.Stat(rootDir)
	if err != nil || !info.IsDir() {
		return
	}

	_ = filepath.WalkDir(rootDir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if entry.IsDir() || entry.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if !match(filepath.ToSlash(path)) {
			return nil
		}

		relativePath, state, ok := buildTrackedFile(path, entry, projectDir)
		if !ok {
			return nil
		}
		retainer.retain(relativePath, state)
		return nil
	})
}

func (c *artifactCollector) countChangedFiles(rootDir string, threshold time.Time, useSnapshot, snapshotTruncated bool, beforeEntries map[string]SnapshotEntry, classOnly bool) int {
	prefix := relativeArtifactPath(c.projectDir, rootDir) + "/"
	count := 0
	check := func(rel string, info fs.FileInfo) {
		if classOnly && !strings.EqualFold(filepath.Ext(info.Name()), ".class") {
			return
		}
		state := SnapshotEntry{ModTimeUnixNano: info.ModTime().UnixNano(), SizeBytes: info.Size()}
		if shouldReportState(prefix+rel, state, threshold, useSnapshot, snapshotTruncated, beforeEntries) {
			count++
		}
	}
	if c.hintRoot != nil {
		c.walkOutputFiles(rootDir, check)
		return count
	}
	_ = filepath.WalkDir(rootDir, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && path != rootDir && !entry.IsDir() && entry.Type()&fs.ModeSymlink == 0 {
			if info, err := entry.Info(); err == nil {
				check(filepath.ToSlash(path[len(rootDir)+1:]), info)
			}
		}
		return nil
	})
	return count
}

func relativeArtifactPath(projectDir, path string) string {
	relativePath, err := filepath.Rel(projectDir, path)
	if err != nil {
		relativePath = path
	}
	return filepath.ToSlash(relativePath)
}

func addHintArtifact(resolvedPath, projectDir string, threshold time.Time, snapshot Snapshot, collector *artifactCollector) {
	if collector.isHintCoveredExact(resolvedPath) {
		return
	}
	hint := collector.openHint(resolvedPath)
	if hint == nil {
		return
	}
	defer hint.close()
	entry := hint.info
	if _, ok := artifactKind(filepath.Base(resolvedPath), entry.IsDir()); !ok {
		return
	}
	artifactPath := relativeArtifactPath(projectDir, resolvedPath)
	if !collector.matchesScope(Artifact{Path: artifactPath}) || !collector.canClaimResolvedHint(resolvedPath, entry) {
		return
	}
	dirEntry := hintEntry{fs.FileInfoToDirEntry(entry), filepath.Base(resolvedPath)}
	var baseline *bundleSnapshotEvidence
	if snapshot.Captured && entry.IsDir() {
		if before, ok := snapshot.ArtifactEntries[artifactPath]; ok && before.partial {
			baseline = before.bundle
		}
	}
	artifact, state, ok := buildArtifactWithBaseline(resolvedPath, dirEntry, projectDir, false, baseline, collector.addError, hint.walkDir)
	// Remember the exact lookup even when unchanged. Only a reported hit
	// can suppress other spellings that identify the same file.
	claim := claimedHint{path: resolvedPath}
	if ok && shouldReportHintState(artifact.Path, state, threshold, snapshot) {
		claim.info = entry
		collector.record(artifact, true)
	} else if cached := collector.available; ok && cached != nil && cached.matchesScope(artifact) {
		cached.coveredHints = collector.coveredHints
		if cached.claimResolvedHint(resolvedPath, entry) {
			cached.add(artifact)
		}
	}
	collector.claimedHints = append(collector.claimedHints, claim)
}

func addAvailableHintArtifact(resolvedPath, projectDir string, collector *artifactCollector) {
	if collector.isHintCoveredExact(resolvedPath) {
		return
	}
	hint := collector.openHint(resolvedPath)
	if hint == nil {
		return
	}
	defer hint.close()
	entry := hint.info
	if _, ok := artifactKind(filepath.Base(resolvedPath), entry.IsDir()); !ok {
		return
	}
	artifactPath := relativeArtifactPath(projectDir, resolvedPath)
	if !collector.matchesScope(Artifact{Path: artifactPath}) {
		return
	}
	if !collector.claimResolvedHint(resolvedPath, entry) {
		return
	}

	dirEntry := hintEntry{fs.FileInfoToDirEntry(entry), filepath.Base(resolvedPath)}
	artifact, _, ok := buildArtifactWithBaseline(resolvedPath, dirEntry, projectDir, false, nil, collector.addError, hint.walkDir)
	if !ok {
		return
	}
	collector.add(artifact)
}

func buildArtifact(path string, entry fs.DirEntry, projectDir string, reportError func(string, error)) (Artifact, SnapshotEntry, bool) {
	return buildArtifactWithBaseline(path, entry, projectDir, false, nil, reportError, filepath.WalkDir)
}

func buildArtifactWithBaseline(path string, entry fs.DirEntry, projectDir string, captureEvidence bool, baseline *bundleSnapshotEvidence, reportError func(string, error), walk func(string, fs.WalkDirFunc) error) (Artifact, SnapshotEntry, bool) {
	info, err := entry.Info()
	if err != nil {
		if reportError != nil {
			reportError(path, err)
		}
		return Artifact{}, SnapshotEntry{}, false
	}

	kind, ok := artifactKind(entry.Name(), entry.IsDir())
	if !ok {
		return Artifact{}, SnapshotEntry{}, false
	}

	artifactPath := relativeArtifactPath(projectDir, path)

	state := SnapshotEntry{
		ModTimeUnixNano: info.ModTime().UnixNano(),
		SizeBytes:       info.Size(),
		Kind:            kind,
	}
	if entry.IsDir() {
		if pinned, ok := entry.(*rootedArtifactEntry); ok {
			walk = pinned.hint.walkDir
		}
		state = directorySnapshot(path, info.ModTime(), captureEvidence, baseline, reportError, walk)
		state.Kind = kind
	}

	return Artifact{
		Kind:      kind,
		Path:      artifactPath,
		SizeBytes: state.SizeBytes,
	}, state, true
}

func buildTrackedFile(path string, entry fs.DirEntry, projectDir string) (string, SnapshotEntry, bool) {
	info, err := entry.Info()
	if err != nil {
		return "", SnapshotEntry{}, false
	}

	relativePath, err := filepath.Rel(projectDir, path)
	if err != nil {
		relativePath = path
	}

	return filepath.ToSlash(relativePath), SnapshotEntry{
		ModTimeUnixNano: info.ModTime().UnixNano(),
		SizeBytes:       info.Size(),
	}, true
}

func snapshotChanged(before, current SnapshotEntry, threshold time.Time) bool {
	if before.partial {
		// A newly readable file can raise the maximum timestamp without a rebuild.
		if before.bundle == nil || current.bundle == nil {
			return false
		}
		if before.bundle.rootModTimeUnixNano != current.bundle.rootModTimeUnixNano {
			return true
		}
		return bundleMembersChanged(before.bundle.members, current.bundle.members, current.partial)
	}
	if current.partial {
		// A partial size is unreliable. A newer visible timestamp can still show a rebuild.
		return current.ModTimeUnixNano > before.ModTimeUnixNano && modifiedSince(current.ModTimeUnixNano, threshold)
	}
	return before.ModTimeUnixNano != current.ModTimeUnixNano ||
		before.SizeBytes != current.SizeBytes ||
		before.Kind != current.Kind
}

func bundleMembersChanged(beforeMembers, currentMembers []bundleMemberSnapshot, currentPartial bool) bool {
	if len(beforeMembers) == 0 {
		return false
	}
	currentByPath := make(map[string]bundleMemberSnapshot, len(currentMembers))
	for _, member := range currentMembers {
		currentByPath[member.relPath] = member
	}
	for _, prev := range beforeMembers {
		cur, ok := currentByPath[prev.relPath]
		if !ok {
			if !currentPartial {
				return true
			}
			continue
		}
		if cur.modTimeUnixNano != prev.modTimeUnixNano || cur.sizeBytes != prev.sizeBytes {
			return true
		}
	}
	return false
}

func shouldReportState(path string, current SnapshotEntry, threshold time.Time, useSnapshot, snapshotTruncated bool, beforeEntries map[string]SnapshotEntry) bool {
	if useSnapshot {
		if before, ok := beforeEntries[path]; ok {
			return snapshotChanged(before, current, threshold)
		}
		if !snapshotTruncated {
			return true
		}
		// A bounded snapshot cannot distinguish omitted entries from new files.
	}
	return modifiedSince(current.ModTimeUnixNano, threshold)
}

// Hints can point outside standard roots, so when a snapshot exists we still
// fall back to the mtime gate for hinted paths that were not present before.
func shouldReportHintState(path string, current SnapshotEntry, threshold time.Time, snapshot Snapshot) bool {
	if snapshot.Captured {
		if before, ok := snapshot.ArtifactEntries[path]; ok {
			return snapshotChanged(before, current, threshold)
		}
	}
	return modifiedSince(current.ModTimeUnixNano, threshold)
}

func modifiedSince(modTimeUnixNano int64, threshold time.Time) bool {
	return !time.Unix(0, modTimeUnixNano).Before(threshold)
}

func (c *artifactCollector) visitAvailable(path string, entry fs.DirEntry) error {
	if entry.Type()&fs.ModeSymlink != 0 {
		return nil
	}
	artifact, _, ok := buildArtifact(path, entry, c.projectDir, c.addError)
	if ok {
		c.add(artifact)
		if entry.IsDir() {
			return filepath.SkipDir
		}
	}
	return nil
}

func sortArtifacts(artifacts []Artifact) {
	sort.Slice(artifacts, func(i, j int) bool {
		return artifactLess(artifacts[i], artifacts[j])
	})
}

func artifactLess(left, right Artifact) bool {
	priorityLeft := artifactPriority(left)
	priorityRight := artifactPriority(right)
	if priorityLeft != priorityRight {
		return priorityLeft < priorityRight
	}
	if left.SizeBytes != right.SizeBytes {
		return left.SizeBytes > right.SizeBytes
	}
	if left.Kind != right.Kind {
		return left.Kind < right.Kind
	}
	return left.Path < right.Path
}

func artifactKind(name string, isDir bool) (string, bool) {
	lower := strings.ToLower(name)
	if isDir {
		switch {
		case strings.HasSuffix(lower, ".framework"):
			return "FRAMEWORK", true
		case strings.HasSuffix(lower, ".xcframework"):
			return "XCFRAMEWORK", true
		default:
			return "", false
		}
	}

	switch {
	case strings.HasSuffix(lower, ".apk"):
		return "APK", true
	case strings.HasSuffix(lower, ".aab"):
		return "AAB", true
	case strings.HasSuffix(lower, ".aar"):
		return "AAR", true
	case strings.HasSuffix(lower, ".jar"):
		return "JAR", true
	case strings.HasSuffix(lower, ".war"):
		return "WAR", true
	case strings.HasSuffix(lower, ".ear"):
		return "EAR", true
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"), strings.HasSuffix(lower, ".tar"):
		return "TAR", true
	case strings.HasSuffix(lower, ".zip"):
		return "ZIP", true
	case strings.HasSuffix(lower, ".klib"):
		return "KLIB", true
	case strings.HasSuffix(lower, ".kexe"):
		return "KEXE", true
	default:
		return "", false
	}
}

func artifactPriority(artifact Artifact) int {
	switch artifact.Kind {
	case "APK":
		return 0
	case "AAB":
		return 1
	case "XCFRAMEWORK":
		return 2
	case "FRAMEWORK":
		return 3
	case "ZIP", "TAR", "WAR", "EAR", "KEXE":
		return 4
	case "JAR":
		return 5
	case "KLIB":
		return 6
	case "AAR":
		return 7
	default:
		return 8
	}
}

// NormalizeHint applies the same path cleanup used by ExtractHints without
// copying the source string. Callers retaining the result should clone it.
func NormalizeHint(hint string) string {
	return normalizeArtifactHint(hint)
}

func normalizeArtifactHint(hint string) string {
	hint = strings.TrimSpace(hint)
	hint = strings.TrimPrefix(hint, "file://")
	hint = strings.Trim(hint, `"'()[]{}<>`)
	return trimDirectoryArtifactSuffix(hint)
}

func trimDirectoryArtifactSuffix(raw string) string {
	hint := strings.TrimRight(raw, ".,;:")
	hint = strings.TrimRight(hint, `/\`)
	// Measure boundaries in the original path. Unicode case conversion can change its byte length.
	end, dot := len(hint), -1
	for i := 0; i <= len(hint); i++ {
		if i < len(hint) && hint[i] == '.' {
			dot = i
		}
		if dot < 0 || (i < len(hint) && hint[i] != '/' && hint[i] != '\\') {
			continue
		}
		// An XCFramework takes precedence over an enclosing framework.
		if strings.EqualFold(hint[dot:i], ".xcframework") {
			if !leavesBundle(raw[i:]) {
				return hint[:i]
			}
			// Fall back only to a native ancestor. Mixed separators can otherwise redirect the lookup.
			if end == len(hint) || !pathWithin(filepath.Clean(hint[:end]), filepath.Clean(hint[:i])) {
				return ""
			}
			break
		}
		if end == len(hint) && strings.EqualFold(hint[dot:i], ".framework") {
			end = i
		}
		dot = -1
	}
	if leavesBundle(raw[end:]) {
		return ""
	}
	return hint[:end]
}

// Check for a parent step out of the bundle without redirecting lookup to another path.
func leavesBundle(suffix string) bool {
	if len(suffix) == 0 || (suffix[0] != '/' && suffix[0] != '\\') || !strings.Contains(suffix, "..") {
		return false
	}
	suffix = strings.TrimLeft(strings.TrimRight(suffix, ",;:"), `/\`)
	relative := filepath.Clean(strings.ReplaceAll(suffix, `\`, "/"))
	return relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

func resolveArtifactHintPath(projectDir, hint string) (string, bool) {
	if hint == "" {
		return "", false
	}

	path := hint
	if !filepath.IsAbs(path) {
		path = filepath.Join(projectDir, path)
	}

	absoluteProjectDir, err := filepath.Abs(projectDir)
	if err != nil {
		return "", false
	}
	absolutePath, err := filepath.Abs(path)
	if err != nil {
		return "", false
	}
	relativePath, err := filepath.Rel(absoluteProjectDir, absolutePath)
	if err != nil {
		return "", false
	}
	if relativePath == ".." || strings.HasPrefix(relativePath, ".."+string(filepath.Separator)) {
		return "", false
	}

	return absolutePath, true
}

func directorySnapshot(rootDir string, initialModTime time.Time, captureEvidence bool, baseline *bundleSnapshotEvidence, reportError func(string, error), walk func(string, fs.WalkDirFunc) error) SnapshotEntry {
	summary := SnapshotEntry{
		ModTimeUnixNano: initialModTime.UnixNano(),
	}
	var tracked map[string]struct{}
	var members []bundleMemberSnapshot
	var fileCount, dirCount int
	if baseline != nil && len(baseline.members) > 0 {
		tracked = make(map[string]struct{}, len(baseline.members))
		for _, member := range baseline.members {
			tracked[member.relPath] = struct{}{}
		}
		members = make([]bundleMemberSnapshot, 0, len(baseline.members))
	}
	_ = walk(rootDir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			summary.partial = true
			if reportError != nil {
				reportError(path, walkErr)
			}
			return nil
		}
		if path == rootDir || entry.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		var memberPath string
		canCapture := fileCount < maxBundleEvidenceMembers
		if entry.IsDir() {
			canCapture = dirCount < maxBundleEvidenceDirs
		}
		if tracked != nil || (captureEvidence && canCapture) {
			if rel, err := filepath.Rel(rootDir, path); err == nil {
				rel = filepath.ToSlash(rel)
				if _, known := tracked[rel]; tracked == nil || known {
					memberPath = rel
				}
			}
		}
		if entry.IsDir() && memberPath == "" {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			summary.partial = true
			if reportError != nil {
				reportError(path, err)
			}
			return nil
		}
		modTime := info.ModTime().UnixNano()
		var size int64
		if !entry.IsDir() {
			size = info.Size()
			summary.SizeBytes += size
			summary.ModTimeUnixNano = max(summary.ModTimeUnixNano, modTime)
		}
		// A directory timestamp records additions and deletions in readable siblings.
		if memberPath != "" {
			if entry.IsDir() {
				dirCount++
			} else {
				fileCount++
			}
			members = append(members, bundleMemberSnapshot{
				relPath: memberPath, modTimeUnixNano: modTime, sizeBytes: size,
			})
		}
		return nil
	})
	if baseline != nil || (captureEvidence && summary.partial) {
		summary.bundle = &bundleSnapshotEvidence{
			rootModTimeUnixNano: initialModTime.UnixNano(),
			members:             members,
		}
	}
	return summary
}
