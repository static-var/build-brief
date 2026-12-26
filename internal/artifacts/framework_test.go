package artifacts

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func TestStandardRootTreatsFrameworkAsOneArtifact(t *testing.T) {
	project := t.TempDir()
	before := Capture(project)
	const wrapper = "app/build/XCFrameworks/Wrapper.framework"
	const kit = wrapper + "/Kit.xcframework"
	writeFile(t, filepath.Join(project, wrapper, "Info.plist"), "outer")
	writeFile(t, filepath.Join(project, kit, "Info.plist"), "kit")
	hints := []string{kit}
	generated := FindGeneratedWithMetadata(project, time.Time{}, before, hints)
	available := FindAvailableWithMetadata(project, hints)
	for _, result := range [][]Artifact{generated.Artifacts, available.Artifacts} {
		if len(result) != 1 || result[0] != (Artifact{Kind: "FRAMEWORK", Path: wrapper, SizeBytes: 8}) {
			t.Fatalf("expected a single bundle, got %+v", result)
		}
	}
	unchanged := FindGeneratedWithMetadata(project, time.Time{}, Capture(project), hints)
	if unchanged.Metadata.Discovered != 0 || len(unchanged.Artifacts) != 0 {
		t.Fatalf("unchanged bundle contents appear as new artifacts: %+v", unchanged)
	}
}

func TestFrameworkHintParentSteps(t *testing.T) {
	const wrapper = "custom-output/Wrapper.framework"
	const kit = wrapper + "/Kit.xcframework"
	for _, bundle := range []string{wrapper, kit} {
		if got := NormalizeHint(bundle + ".."); got != bundle {
			t.Errorf("expected trailing punctuation to be removed, got %q", got)
		}
	}
	for _, suffix := range []string{"/..", "/..;", `\..`} {
		if got := NormalizeHint(wrapper + suffix); got != "" {
			t.Errorf("expected no bundle for %q, got %q", wrapper+suffix, got)
		}
	}
	for _, tc := range []struct{ suffix, want string }{
		{"/../Info.plist", wrapper},
		{`\..\Info.plist`, wrapper},
		{"/..", wrapper},
		{"/ios/./../Info.plist", kit},
		{"/ios//../../Info.plist", wrapper},
		{"/../../sibling.jar", ""},
		{"/../../../../outside.jar", ""},
	} {
		if got := NormalizeHint(kit + tc.suffix); got != tc.want {
			t.Errorf("NormalizeHint(%q) = %q, want %q", kit+tc.suffix, got, tc.want)
		}
	}
	project := t.TempDir()
	writeFile(t, filepath.Join(project, kit, "Info.plist"), "kit")
	writeFile(t, filepath.Join(project, wrapper, "Info.plist"), "outer")
	writeFile(t, filepath.Join(project, "custom-output/sibling.jar"), "sibling")
	hints := []string{kit + "/../Info.plist", kit + "/../../sibling.jar"}
	got := FindAvailableWithMetadata(project, hints)
	if len(got.Artifacts) != 1 || !containsArtifact(got.Artifacts, "FRAMEWORK", wrapper) {
		t.Fatalf("unexpected navigated hints: %+v", got)
	}
}

func TestFrameworkReportsUnreadableContents(t *testing.T) {
	project := t.TempDir()
	hidden := filepath.Join(project, "app/build/XCFrameworks/Kit.xcframework/hidden")
	writeFile(t, filepath.Join(hidden, "Info.plist"), "contents")
	readable := Capture(project)
	if err := os.Chmod(hidden, 0); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = os.Chmod(hidden, 0755) })
	if _, err := os.ReadDir(hidden); err == nil {
		t.Skip("process can still read the directory")
	}
	started := time.Now().Add(time.Hour)
	lost := FindGeneratedWithMetadata(project, started, readable, nil)
	if lost.Metadata.ErrorCount != 1 || len(lost.Artifacts) != 0 {
		t.Errorf("a partial read must not turn the bundle into a new artifact: %+v", lost)
	}
	const kit = "app/build/XCFrameworks/Kit.xcframework"
	visible := filepath.Join(project, kit, "output")
	writeFile(t, visible, "rebuilt")
	changed := time.Now().Add(time.Minute)
	if err := os.Chtimes(visible, changed, changed); err != nil {
		t.Fatal(err)
	}
	rebuilt := FindGeneratedWithMetadata(project, changed, readable, nil)
	if rebuilt.Metadata.ErrorCount != 1 || len(rebuilt.Artifacts) != 1 || rebuilt.Artifacts[0].Path != kit {
		t.Errorf("expected rebuilt framework and read error, got %+v", rebuilt)
	}
	for i := range maxArtifactsReported + 1 {
		writeFile(t, filepath.Join(project, "app/build/XCFrameworks", fmt.Sprintf("lib-%02d.jar", i)), "jar")
	}
	hints := []string{kit, "app/build/XCFrameworks/lib-20.jar"}
	before := Capture(project)
	generated := FindGeneratedWithMetadata(project, started, before, hints)
	available := FindAvailableWithMetadata(project, hints)
	if got := available.Metadata.Discovered; got != maxArtifactsReported+2 {
		t.Errorf("expected each file to be counted once, got %d", got)
	}
	for _, scan := range []ScanMetadata{generated.Metadata, available.Metadata} {
		if scan.ErrorCount != 1 || len(scan.Errors) != 1 || !strings.Contains(scan.Errors[0], "hidden") || strings.Contains(scan.Errors[0], project) {
			t.Errorf("expected an error relative to the project, got %+v", scan)
		}
	}
	if err := os.Chmod(hidden, 0755); err != nil {
		t.Fatal(err)
	}
	after := FindGeneratedWithMetadata(project, started, before, hints)
	if !after.Metadata.SnapshotTruncated || len(after.Artifacts) != 0 {
		t.Errorf("a partial snapshot must not report an unchanged framework as new: %+v", after)
	}
	const jar = "app/build/libs/copied.jar"
	writeFile(t, filepath.Join(project, jar), "jar")
	copied := FindGeneratedWithMetadata(project, started, before, hints)
	if len(copied.Artifacts) != 1 || copied.Artifacts[0].Path != jar {
		t.Errorf("a partial bundle must not hide a new JAR with an old timestamp: %+v", copied)
	}
}

func TestEscapedArtifactScanErrors(t *testing.T) {
	collector := newArtifactCollector("project")
	collector.addError(filepath.Join("project", "hidden\nentry"), errors.New("no access\x1b[0m"))
	msg := collector.metadata.Errors[0]
	if strings.ContainsAny(msg, "\n\x1b") || int64(len(msg)) != collector.metadata.ErrorBytes {
		t.Fatalf("unexpected scan error: %q", msg)
	}
}

func TestUnreadableSiblingDoesNotInvalidateScannedOutputs(t *testing.T) {
	project := t.TempDir()
	const root = "app/build/XCFrameworks/"
	const nested = root + "Wrapper.framework/Kit.xcframework"
	writeFile(t, filepath.Join(project, nested, "Info.plist"), "kit")
	for i := range maxArtifactsReported + 1 {
		writeFile(t, filepath.Join(project, root, fmt.Sprintf("lib-%02d.jar", i)), "jar")
	}
	blocked := filepath.Join(project, root, "unreadable")
	writeFile(t, filepath.Join(blocked, "ignored"), "contents")
	const hiddenWrapper = root + "unreadable/Hidden.framework"
	const hiddenKit = hiddenWrapper + "/Kit.xcframework"
	writeFile(t, filepath.Join(project, hiddenKit, "Info.plist"), "hidden kit")
	before := Capture(project)
	const recovered = root + "unreadable/recovered.jar"
	writeFile(t, filepath.Join(project, recovered), "recovered")
	if err := os.Chmod(blocked, 0100); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = os.Chmod(blocked, 0755) })
	if _, err := os.ReadDir(blocked); err == nil {
		t.Skip("process can still read the directory")
	}
	hints := []string{nested, root + "lib-20.jar", recovered, hiddenKit, hiddenWrapper}
	available := FindAvailableWithMetadata(project, hints)
	if available.Metadata.ErrorCount != 1 || available.Metadata.Discovered != maxArtifactsReported+4 || !containsArtifact(available.Artifacts, "FRAMEWORK", hiddenWrapper) {
		t.Errorf("expected a single discovery per output and one read error: %+v", available.Metadata)
	}
	generated := FindGeneratedWithMetadata(project, time.Time{}, before, hints)
	if generated.Metadata.ErrorCount != 1 || generated.Metadata.Discovered != 1 || !containsArtifact(generated.Artifacts, "JAR", recovered) {
		t.Errorf("expected only the hinted JAR and one read error: %+v", generated)
	}
}

func TestPartialFrameworkDoesNotProveRebuild(t *testing.T) {
	start := time.Now()
	before := SnapshotEntry{partial: true, ModTimeUnixNano: start.Add(-time.Hour).UnixNano()}
	for _, partial := range []bool{true, false} {
		visible := SnapshotEntry{partial: partial, ModTimeUnixNano: start.UnixNano()}
		if snapshotChanged(before, visible, start) {
			t.Errorf("a newly readable file was mistaken for a rebuild (partial=%v)", partial)
		}
	}
}

func TestRecoveredBundleHintUsesPlatformCaseRules(t *testing.T) {
	project := t.TempDir()
	const bundle = "custom/Hidden.framework"
	writeFile(t, filepath.Join(project, bundle, "Kit.xcframework", "Info.plist"), "kit")
	alias := filepath.Join(project, "custom", "hidden.framework")
	sameFS := false
	if info1, err1 := os.Lstat(filepath.Join(project, bundle)); err1 == nil {
		if info2, err2 := os.Lstat(alias); err2 == nil && os.SameFile(info1, info2) {
			sameFS = true
		}
	}
	if !sameFS {
		// Case-sensitive filesystem: create a second distinct bundle differing only in case.
		writeFile(t, filepath.Join(alias, "Info.plist"), "lower")
	}
	hints := []string{
		filepath.Join(project, bundle, "Kit.xcframework"),
		alias,
	}
	c := newArtifactCollector(project)
	c.setCoverage(filepath.Join(project, "custom"), hints, false)
	info0, err := os.Lstat(hints[0])
	if err != nil {
		t.Fatal(err)
	}
	info1, err := os.Lstat(hints[1])
	if err != nil {
		t.Fatal(err)
	}
	if !c.claimResolvedHint(hints[0], info0) {
		t.Fatalf("expected first bundle hint %q to be claimed", hints[0])
	}
	wantSecond := !sameFS
	if got := c.claimResolvedHint(hints[1], info1); got != wantSecond {
		t.Fatalf("claimResolvedHint(%q) = %v, want %v (sameFS=%v)", hints[1], got, wantSecond, sameFS)
	}
}

func TestHintDeduplicationScopeLookupAndStaleCoverage(t *testing.T) {
	project := t.TempDir()
	// Out-of-scope first hint must not suppress an in-scope case-variant alias.
	writeFile(t, filepath.Join(project, "app", "out.jar"), "jar")
	scoped := FindAvailableScopedWithMetadata(project, []string{"APP/out.jar", "app/out.jar"}, []string{"app"})
	if len(scoped.Artifacts) != 1 || scoped.Artifacts[0].Path != "app/out.jar" {
		t.Fatalf("out-of-scope first hint suppressed in-scope artifact: %+v", scoped)
	}

	// Nonexistent first hint must not suppress an existing second hint.
	writeFile(t, filepath.Join(project, "custom", "lower.jar"), "jar")
	available := FindAvailableWithMetadata(project, []string{"custom/NONEXISTENT.jar", "custom/lower.jar"})
	if len(available.Artifacts) != 1 || available.Artifacts[0].Path != "custom/lower.jar" {
		t.Fatalf("nonexistent hint suppressed valid artifact: %+v", available)
	}

	// Rewriting a covered hint to its outer bundle removes stale exact coverage.
	root := filepath.Join(project, "app", "build", "XCFrameworks")
	nested := filepath.Join(root, "unreadable", "Hidden.framework", "Kit.xcframework")
	outer := filepath.Join(root, "unreadable", "Hidden.framework")
	hints := []string{nested}
	c := newArtifactCollector(project)
	c.setCoverage(root, hints, true)
	if !c.coveredHints[nested] {
		t.Fatalf("expected nested hint to start covered")
	}
	c.setCoverage(filepath.Join(root, "unreadable"), hints, false)
	if hints[0] != outer {
		t.Fatalf("expected rewritten hint %q, got %q", outer, hints[0])
	}
	if _, stale := c.coveredHints[nested]; stale {
		t.Fatalf("expected stale exact coverage key %q to be deleted", nested)
	}
	if c.coveredHints[outer] {
		t.Fatalf("expected outer bundle %q to be uncovered", outer)
	}
}

func TestPartialBaselineDetectsTrueRebuildWithoutFalsePositives(t *testing.T) {
	project := t.TempDir()
	const kit = "app/build/XCFrameworks/Kit.xcframework"
	hidden := filepath.Join(project, kit, "a_hidden")
	for i := range maxBundleEvidenceMembers + 10 {
		writeFile(t, filepath.Join(hidden, fmt.Sprintf("f-%03d.dat", i)), "hidden")
	}
	visible := filepath.Join(project, kit, "z_visible", "output")
	writeFile(t, visible, "v1")
	oldTime := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(visible, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(hidden, 0); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = os.Chmod(hidden, 0755) })
	if _, err := os.ReadDir(hidden); err == nil {
		t.Skip("process can still read the directory")
	}

	before := Capture(project)
	beforeEntry, ok := before.ArtifactEntries[kit]
	if !ok || !beforeEntry.partial || beforeEntry.bundle == nil {
		t.Fatalf("expected partial baseline with bundle evidence, got %+v", beforeEntry)
	}
	started := time.Now().Add(time.Hour)

	// 1. Permission recovery with many newly readable files before z_visible must NOT report a rebuild.
	if err := os.Chmod(hidden, 0755); err != nil {
		t.Fatal(err)
	}
	recovered := FindGeneratedWithMetadata(project, started, before, nil)
	if len(recovered.Artifacts) != 0 {
		t.Fatalf("permission recovery without rebuild was reported as generated: %+v", recovered.Artifacts)
	}

	// 2. Modifying a known visible member MUST report a rebuild even while hidden is unreadable again.
	if err := os.Chmod(hidden, 0); err != nil {
		t.Fatal(err)
	}
	// Add and remove a file in a readable sibling while the baseline is partial.
	dir := filepath.Dir(visible)
	added := filepath.Join(dir, "added")
	writeFile(t, added, "new")
	later := started.Add(time.Minute)
	if err := os.Chtimes(dir, later, later); err != nil {
		t.Fatal(err)
	}
	if got := FindGeneratedWithMetadata(project, started, before, nil); !containsArtifact(got.Artifacts, "XCFRAMEWORK", kit) {
		t.Errorf("missing nested addition: %+v", got.Artifacts)
	}
	withAdded := Capture(project)
	if err := os.Remove(added); err != nil {
		t.Fatal(err)
	}
	if got := FindGeneratedWithMetadata(project, started, withAdded, nil); !containsArtifact(got.Artifacts, "XCFRAMEWORK", kit) {
		t.Errorf("missing nested deletion: %+v", got.Artifacts)
	}
	before = Capture(project)
	writeFile(t, visible, "v2-updated")
	rebuiltPartial := FindGeneratedWithMetadata(project, started, before, nil)
	if len(rebuiltPartial.Artifacts) != 1 || rebuiltPartial.Artifacts[0].Path != kit {
		t.Fatalf("expected rebuild of known visible member under partial read, got %+v", rebuiltPartial)
	}

	// 3. Modifying a known visible member MUST also report a rebuild after hidden recovers with >64 files.
	if err := os.Chmod(hidden, 0755); err != nil {
		t.Fatal(err)
	}
	rebuiltFull := FindGeneratedWithMetadata(project, started, before, nil)
	if len(rebuiltFull.Artifacts) != 1 || rebuiltFull.Artifacts[0].Path != kit {
		t.Fatalf("expected rebuild of known visible member after recovery, got %+v", rebuiltFull)
	}

	// 4. Bundle directory itself changing (with zero visible files at baseline) MUST report a rebuild.
	const emptyKit = "app/build/XCFrameworks/Empty.xcframework"
	emptyHidden := filepath.Join(project, emptyKit, "hidden")
	writeFile(t, filepath.Join(emptyHidden, "Info.plist"), "secret")
	if err := os.Chmod(emptyHidden, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(emptyHidden, 0755) })
	beforeEmpty := Capture(project)
	kitDir := filepath.Join(project, emptyKit)
	writeFile(t, filepath.Join(kitDir, "new-member"), "fresh")
	newDirTime := time.Now().Add(2 * time.Minute)
	if err := os.Chtimes(kitDir, newDirTime, newDirTime); err != nil {
		t.Fatal(err)
	}
	rebuiltDir := FindGeneratedWithMetadata(project, started, beforeEmpty, nil)
	if len(rebuiltDir.Artifacts) != 1 || rebuiltDir.Artifacts[0].Path != emptyKit {
		t.Fatalf("expected bundle dir mtime change to report rebuild, got %+v", rebuiltDir)
	}

	// 5. Partial bundle evidence remains bounded when many visible files exist.
	const bigKit = "app/build/XCFrameworks/Big.xcframework"
	for i := range maxBundleEvidenceMembers + 25 {
		writeFile(t, filepath.Join(project, bigKit, fmt.Sprintf("v-%03d.dat", i)), "x")
	}
	bigHidden := filepath.Join(project, bigKit, "hidden")
	writeFile(t, filepath.Join(bigHidden, "Info.plist"), "x")
	if err := os.Chmod(bigHidden, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(bigHidden, 0755) })
	for i := range maxBundleEvidenceDirs + 10 {
		if err := os.Mkdir(filepath.Join(project, bigKit, fmt.Sprintf("dir-%03d", i)), 0755); err != nil {
			t.Fatal(err)
		}
	}
	bigBefore := Capture(project)
	if got := len(bigBefore.ArtifactEntries[bigKit].bundle.members); got != maxBundleEvidenceMembers+maxBundleEvidenceDirs {
		t.Errorf("unexpected number of tracked files and directories: %d", got)
	}
	if err := os.Chmod(bigHidden, 0755); err != nil {
		t.Fatal(err)
	}
	if got := FindGeneratedWithMetadata(project, started, bigBefore, nil); containsArtifact(got.Artifacts, "XCFRAMEWORK", bigKit) {
		t.Fatal("permission recovery was reported as a change to a large bundle")
	}
	overflow := filepath.Join(project, bigKit, fmt.Sprintf("v-%03d.dat", maxBundleEvidenceMembers))
	writeFile(t, overflow, "changed")
	if got := FindGeneratedWithMetadata(project, started, bigBefore, nil); !containsArtifact(got.Artifacts, "XCFRAMEWORK", bigKit) {
		t.Fatal("missed a rewrite beyond the member limit after permission recovery")
	}
	if err := os.Chmod(bigHidden, 0); err != nil {
		t.Fatal(err)
	}
	if got := FindGeneratedWithMetadata(project, started, bigBefore, nil); !containsArtifact(got.Artifacts, "XCFRAMEWORK", bigKit) {
		t.Fatal("missed a rewrite beyond the member limit with a partial scan")
	}
	bigBefore = Capture(project)
	// Directories sort first, but must not take the last tracked file's slot.
	tracked := filepath.Join(project, bigKit, fmt.Sprintf("v-%03d.dat", maxBundleEvidenceMembers-1))
	writeFile(t, tracked, "changed")
	if got := FindGeneratedWithMetadata(project, started, bigBefore, nil); !containsArtifact(got.Artifacts, "XCFRAMEWORK", bigKit) {
		t.Fatalf("missed an in-place rewrite after many directories: %+v", got)
	}
	// The parent sorts beyond the directory limit, but its first file is tracked.
	nested := filepath.Join(project, bigKit, fmt.Sprintf("dir-%03d", maxBundleEvidenceDirs), "output")
	writeFile(t, nested, "old")
	beforeDeletion := Capture(project)
	if err := os.Remove(nested); err != nil {
		t.Fatal(err)
	}
	if got := FindGeneratedWithMetadata(project, started, beforeDeletion, nil); !containsArtifact(got.Artifacts, "XCFRAMEWORK", bigKit) {
		t.Fatal("missed deletion under an untracked directory while hidden remained unreadable")
	}
}

func TestPartialBundleErrorsUnderExcludedDirectory(t *testing.T) {
	root := t.TempDir()
	const hidden = "hidden"
	for i := range maxBundleEvidenceMembers + 1 {
		writeFile(t, filepath.Join(root, fmt.Sprintf("visible-%03d", i)), "old")
	}
	walk := func(capture bool) func(string, fs.WalkDirFunc) error {
		return func(root string, visit fs.WalkDirFunc) error {
			dir := filepath.Join(root, hidden)
			if capture {
				visit(dir, nil, fs.ErrPermission)
			} else {
				for i := range maxBundleEvidenceDirs + 1 {
					visit(filepath.Join(dir, fmt.Sprint(i)), nil, fs.ErrPermission)
				}
			}
			return filepath.WalkDir(root, visit)
		}
	}
	start := time.Now()
	before := directorySnapshot(root, start, true, nil, nil, walk(true))
	check := func(want bool) {
		t.Helper()
		after := directorySnapshot(root, start, false, before.bundle, nil, walk(false))
		if snapshotChanged(before, after, start) != want {
			t.Fatalf("expected change=%t with errors confined to an excluded subtree", want)
		}
	}
	check(false)
	last := filepath.Join(root, fmt.Sprintf("visible-%03d", maxBundleEvidenceMembers))
	writeFile(t, last, "rewritten")
	check(true)
	lost := func(root string, visit fs.WalkDirFunc) error {
		return walk(false)(root, func(path string, entry fs.DirEntry, err error) error {
			if path == last {
				return visit(path, entry, fs.ErrPermission)
			}
			return visit(path, entry, err)
		})
	}
	after := directorySnapshot(root, start, false, before.bundle, nil, lost)
	if snapshotChanged(before, after, start) {
		t.Error("an additional read error outside the excluded directory was counted as a rewrite")
	}
}

func TestPartialDirectoryReadRetainsReturnedFiles(t *testing.T) {
	// Change visibility independently of file and directory timestamps.
	const root = "bundle"
	const dir = root + "/partial"
	const seen, hidden = dir + "/seen", dir + "/hidden"
	files := fstest.MapFS{
		seen:   {Data: []byte("old")},
		hidden: {Data: []byte("unreadable at capture")},
	}
	for i := range maxBundleEvidenceMembers {
		files[fmt.Sprintf("%s/file-%03d", root, i)] = &fstest.MapFile{Data: []byte("old")}
	}
	walk := func(partial, hideSeen bool) func(string, fs.WalkDirFunc) error {
		return func(root string, visit fs.WalkDirFunc) error {
			return fs.WalkDir(files, root, func(path string, entry fs.DirEntry, err error) error {
				if partial && (path == hidden || (hideSeen && path == seen)) {
					return nil
				}
				if err := visit(filepath.FromSlash(path), entry, err); err != nil {
					return err
				}
				if partial && path == dir {
					return visit(filepath.FromSlash(path), entry, fs.ErrPermission)
				}
				return nil
			})
		}
	}
	start := time.Now()
	before := directorySnapshot(root, start, true, nil, nil, walk(true, false))
	if !before.partial || before.bundle == nil {
		t.Fatal("expected partial snapshot")
	}
	check := func(want bool) {
		t.Helper()
		for _, partial := range []bool{true, false} {
			after := directorySnapshot(root, start, false, before.bundle, nil, walk(partial, false))
			if snapshotChanged(before, after, start) != want {
				t.Errorf("partial=%t: expected changed=%t", partial, want)
			}
		}
	}
	check(false)
	less := directorySnapshot(root, start, false, before.bundle, nil, walk(true, true))
	if snapshotChanged(before, less, start) {
		t.Fatal("losing access to a returned file was reported as a deletion")
	}
	files[seen].Data = []byte("rewritten")
	check(true)
}

func TestRejectedAliasesDoNotClaimHints(t *testing.T) {
	project := t.TempDir()
	const actual = "APP/build/libs/Lib.jar"
	const alias = "app/build/libs/lib.jar"
	path := filepath.Join(project, actual)
	writeFile(t, path, "old")
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(project, alias)); err != nil {
		t.Skip("requires case-insensitive lookup")
	}
	scoped := FindAvailableScopedWithMetadata(project, []string{actual, alias}, []string{"app"})
	if !containsArtifact(scoped.Artifacts, "JAR", alias) {
		t.Errorf("walk coverage suppressed in-scope alias: %+v", scoped)
	}
	before := Capture(project)
	writeFile(t, path, "new and larger")
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	c := newArtifactCollector(project)
	c.pinHints()
	defer c.closeHints()
	for _, rel := range []string{alias, actual} {
		addHintArtifact(filepath.Join(project, rel), project, time.Now(), before, c)
	}
	if !containsArtifact(c.artifacts, "JAR", actual) {
		t.Errorf("rejected alias suppressed a size change: %+v", c.artifacts)
	}
}

func TestRepeatedGeneratedBundleHintsReportOneReadError(t *testing.T) {
	project := t.TempDir()
	const bundle = "app/build/custom/Kit.xcframework"
	hidden := filepath.Join(project, bundle, "hidden")
	writeFile(t, filepath.Join(hidden, "Info.plist"), "hidden")
	if err := os.Chmod(hidden, 0); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = os.Chmod(hidden, 0755) })
	if _, err := os.ReadDir(hidden); err == nil {
		t.Skip("process can still read the directory")
	}
	hints := []string{bundle, filepath.Join(project, bundle)}
	got := FindGeneratedWithMetadata(project, time.Time{}, Snapshot{}, hints)
	if !containsArtifact(got.Artifacts, "XCFRAMEWORK", bundle) || got.Metadata.Discovered != 1 || got.Metadata.ErrorCount != 1 {
		t.Fatalf("expected one bundle and one read error: %+v", got)
	}
	stale := FindGeneratedWithMetadata(project, time.Now().Add(time.Hour), Snapshot{}, hints)
	if stale.Metadata.Discovered != 0 || stale.Metadata.ErrorCount != 1 {
		t.Fatalf("expected one read error for repeated unchanged bundle hints: %+v", stale)
	}

}

func TestScopedBundleAliasStopsAtOuterFramework(t *testing.T) {
	project := t.TempDir()
	const outer = "app/build/XCFrameworks/Wrapper.framework"
	const nested = outer + "/Kit.xcframework"
	writeFile(t, filepath.Join(project, "APP/build/XCFrameworks/Wrapper.framework/Kit.xcframework/Info.plist"), "kit")
	if _, err := os.Stat(filepath.Join(project, nested)); err != nil {
		t.Skip("requires case-insensitive lookup")
	}
	got := FindAvailableScopedWithMetadata(project, []string{nested}, []string{"app"})
	if got.Metadata.Discovered != 1 || !containsArtifact(got.Artifacts, "FRAMEWORK", outer) {
		t.Fatalf("expected only the in-scope outer bundle: %+v", got)
	}
}

func TestNestedHintInSkippedBuildTree(t *testing.T) {
	project := t.TempDir()
	const kit = "buildSrc/build/XCFrameworks/Wrapper.framework/Kit.xcframework"
	writeFile(t, filepath.Join(project, kit, "Info.plist"), "kit")
	result := FindAvailableScopedWithMetadata(project, []string{kit}, []string{kit})
	if result.Metadata.Discovered != 1 || !containsArtifact(result.Artifacts, "XCFRAMEWORK", kit) {
		t.Fatalf("expected the explicitly hinted kit in a skipped build tree: %+v", result)
	}
}

func TestOuterFrameworkCaseAliasesShareCoverage(t *testing.T) {
	project := t.TempDir()
	const outer = "APP/build/XCFrameworks/Wrapper.framework"
	const kit = outer + "/Kit.xcframework"
	const alias = "app/build/XCFrameworks/Wrapper.framework/Kit.xcframework"
	writeFile(t, filepath.Join(project, kit, "Info.plist"), "kit")
	if _, err := os.Stat(filepath.Join(project, alias)); err != nil {
		t.Skip("requires case-insensitive lookup")
	}
	hints := []string{kit, alias}
	snap := Capture(project)
	available := FindAvailableWithMetadata(project, hints)
	if available.Metadata.Discovered != 1 || !containsArtifact(available.Artifacts, "FRAMEWORK", outer) {
		t.Errorf("one wrapper expected, got %+v", available)
	}
	fresh := FindGeneratedWithMetadata(project, time.Time{}, snap, hints)
	if fresh.Metadata.Discovered != 0 {
		t.Errorf("unchanged alias was reported as new: %+v", fresh)
	}
}

func TestOuterFrameworkViaModuleSymlink(t *testing.T) {
	project := t.TempDir()
	const outer = "alias/build/XCFrameworks/Wrapper.framework"
	const kit = outer + "/Kit.xcframework"
	writeFile(t, filepath.Join(project, "app/build/XCFrameworks/Wrapper.framework/Kit.xcframework/Info.plist"), "kit")
	if err := os.Symlink("app", filepath.Join(project, "alias")); err != nil {
		t.Skip(err)
	}
	result := FindAvailableScopedWithMetadata(project, []string{kit}, []string{"alias"})
	if result.Metadata.Discovered != 1 || !containsArtifact(result.Artifacts, "FRAMEWORK", outer) {
		t.Fatalf("expected alias of the visited wrapper: %+v", result)
	}
}
