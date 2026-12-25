package fsutil

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOpenConfinedDirectoryRejectsLinkedComponents(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "app", "build", "test-results"), 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.Symlink("app", "alias"); err != nil {
		t.Skip(err)
	}
	for _, path := range []string{"alias", filepath.Join("alias", "build", "test-results"), filepath.Join("app", "build", "test-results")} {
		r, err := OpenConfinedDirectory(root, path)
		if err != nil {
			t.Fatal(err)
		}
		if r != nil {
			r.Close()
		}
		if (r != nil) != (path == filepath.Join("app", "build", "test-results")) {
			t.Errorf("unexpected directory selection for %q", path)
		}
	}
}
