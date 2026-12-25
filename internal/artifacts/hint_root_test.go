package artifacts

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestHintFollowsOnlyLocalModuleAliases(t *testing.T) {
	project := t.TempDir()
	target := filepath.Join(project, "lib")
	writeFile(t, filepath.Join(target, "out.jar"), "jar")
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "out.jar"), "outside")
	for name, dest := range map[string]string{"first": target, "second": filepath.Join(project, "first"), "bad": outside, "escaped": filepath.Join(project, "bad"), "loop": filepath.Join(project, "loop")} {
		if err := os.Symlink(dest, filepath.Join(project, name)); err != nil {
			t.Skip(err)
		}
	}
	result := FindAvailableWithMetadata(project, []string{
		"second/out.jar", "escaped/out.jar", "loop/out.jar",
		"bad/Kit.framework", "loop/Kit.framework", "lib/out.jar/Kit.framework",
	})
	if result.Metadata.ErrorCount != 0 || len(result.Artifacts) != 1 || !containsArtifact(result.Artifacts, "JAR", "second/out.jar") {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestHintsKeepProjectAndBundleIdentity(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "project")
	bundle := filepath.Join(project, "Kit.framework")
	writeFile(t, filepath.Join(bundle, "original"), "file")
	writeFile(t, filepath.Join(project, "out.jar"), "jar")
	c := newArtifactCollector(project)
	c.pinHints()
	defer c.closeHints()
	h := c.openHint(bundle)
	if h == nil {
		t.Fatal("missing bundle")
	}
	defer h.close()
	if err := os.Rename(bundle, bundle+"-old"); err != nil {
		t.Skip(err)
	}
	writeFile(t, filepath.Join(bundle, "different"), "other")
	var names []string
	if err := h.walkDir(bundle, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			names = append(names, entry.Name())
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(names) != 1 || names[0] != "original" {
		t.Fatalf("wrong bundle members: %v", names)
	}
	if err := os.Rename(project, project+"-old"); err != nil {
		t.Skip(err)
	}
	writeFile(t, filepath.Join(project, "out.jar"), "other")
	out := c.openHint(filepath.Join(project, "out.jar"))
	if out == nil {
		t.Fatal("lost original project")
	}
	defer out.close()
	if out.info.Size() != 3 {
		t.Fatal("read file from replacement project")
	}
}

func TestMixedProjectScanDiscardsBothSetsOfArtifacts(t *testing.T) {
	project := filepath.Join(t.TempDir(), "project")
	writeFile(t, filepath.Join(project, "old.jar"), "jar")
	c := newArtifactCollector(project)
	c.pinHints()
	defer c.closeHints()
	if err := os.Rename(project, project+"-old"); err != nil {
		t.Skip(err)
	}
	c.metadata.HintsTruncated = true
	c.metadata.SnapshotTruncated = true
	writeFile(t, filepath.Join(project, "build", "libs", "new.jar"), "jar")
	scanAvailableBuildDir(filepath.Join(project, "build"), project, c, nil)
	addAvailableHintArtifact(filepath.Join(project, "old.jar"), project, c)
	if len(c.artifacts) != 1 || c.artifacts[0].Path != "old.jar" || c.metadata.ErrorCount != 0 {
		t.Fatalf("expected only the original candidate and no lookup in the replacement, got %v %+v", c.artifacts, c.metadata)
	}
	c.addError(filepath.Join(project, "private-name"), fs.ErrPermission)
	meta := c.finishScan()
	const want = ".: project directory changed during artifact discovery"
	if meta.ErrorCount != 1 || len(meta.Errors) != 1 || meta.Errors[0] != want || meta.ErrorBytes != int64(len(want)) || meta.ErrorsTruncated {
		t.Fatalf("unexpected diagnostics from rejected scan: %+v", meta)
	}
	if len(c.artifacts) != 0 || !meta.Truncated || !meta.HintsTruncated || !meta.SnapshotTruncated || meta.Discovered != 0 || meta.Reported != 0 {
		t.Fatalf("mixed scan escaped validation: %+v %+v", c.artifacts, meta)
	}
}

func TestWalkDoesNotPublishTemporaryReplacement(t *testing.T) {
	project := filepath.Join(t.TempDir(), "project")
	writeFile(t, filepath.Join(project, "original.jar"), "jar")
	writeFile(t, filepath.Join(project, "build/libs/only-original.jar"), "original")
	c := newArtifactCollector(project)
	c.pinHints()
	defer c.closeHints()
	if err := os.Rename(project, project+"-old"); err != nil {
		t.Skip(err)
	}
	writeFile(t, filepath.Join(project, "build", "libs", "replacement.jar"), "not original")
	scanAvailableBuildDir(filepath.Join(project, "build"), project, c, nil)
	if err := os.Rename(project, project+"-other"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(project+"-old", project); err != nil {
		t.Fatal(err)
	}
	addAvailableHintArtifact(filepath.Join(project, "original.jar"), project, c)
	c.finishScan()
	if len(c.artifacts) != 2 || !containsArtifact(c.artifacts, "JAR", "original.jar") || !containsArtifact(c.artifacts, "JAR", "build/libs/only-original.jar") {
		t.Fatalf("combined different checkouts: %+v", c.artifacts)
	}
}

func TestRejectedWalkRetriesHintAtOuterBundle(t *testing.T) {
	project := filepath.Join(t.TempDir(), "project")
	if err := os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	c := newArtifactCollector(project)
	c.pinHints()
	defer c.closeHints()
	if err := os.Rename(project, project+"-old"); err != nil {
		t.Skip(err)
	}
	build := filepath.Join(project, "build")
	bundle := filepath.Join(build, "libs", "Kit.framework")
	nested := filepath.Join(bundle, "Nested.xcframework")
	file := filepath.Join(build, "libs", "app.jar")
	hints := []string{nested, file}
	writeFile(t, filepath.Join(nested, "binary"), "replacement")
	writeFile(t, file, "replacement")
	// Supply a stale listing to exercise rejection independently of pinned discovery.
	walkArtifactRoot(filepath.Join(build, "libs"), c, hints, c.visitAvailable)
	if c.metadata.ErrorCount != 2 || len(c.artifacts) != 0 {
		t.Fatalf("expected two rejected candidates: %+v", c.metadata)
	}
	if err := os.Rename(project, project+"-other"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(project+"-old", project); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(nested, "binary"), "original")
	writeFile(t, file, "original")
	for _, hint := range hints {
		addAvailableHintArtifact(hint, project, c)
	}
	c.finishScan()
	if len(c.artifacts) != 2 || !containsArtifact(c.artifacts, "FRAMEWORK", "build/libs/Kit.framework") || !containsArtifact(c.artifacts, "JAR", "build/libs/app.jar") {
		t.Fatalf("lost retried candidates or reported a nested bundle: %+v", c.artifacts)
	}
}
