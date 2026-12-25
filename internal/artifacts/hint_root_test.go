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
	result := FindAvailableWithMetadata(project, []string{"second/out.jar", "escaped/out.jar", "loop/out.jar"})
	if len(result.Artifacts) != 1 || !containsArtifact(result.Artifacts, "JAR", "second/out.jar") {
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
	if len(c.artifacts) != 1 || c.artifacts[0].Path != "old.jar" || c.metadata.ErrorCount != 1 {
		t.Fatalf("expected only original candidate and a lookup error, got %v %+v", c.artifacts, c.metadata)
	}
	meta := c.finishScan()
	if len(c.artifacts) != 0 || !meta.Truncated || !meta.HintsTruncated || !meta.SnapshotTruncated || meta.ErrorCount != 2 || len(meta.Errors) != 2 || meta.Discovered != 0 || meta.Reported != 0 {
		t.Fatalf("mixed scan escaped validation: %+v %+v", c.artifacts, meta)
	}
}

func TestWalkDoesNotPublishTemporaryReplacement(t *testing.T) {
	project := filepath.Join(t.TempDir(), "project")
	writeFile(t, filepath.Join(project, "original.jar"), "jar")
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
	if len(c.artifacts) != 1 || c.artifacts[0].Path != "original.jar" {
		t.Fatalf("combined different checkouts: %+v", c.artifacts)
	}
}
