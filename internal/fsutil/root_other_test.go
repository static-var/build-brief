//go:build !unix

package fsutil

import (
	"os"
	"testing"
)

func TestDirectoryChildRejectsLinkToRenamedOriginal(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.Mkdir("app", 0700); err != nil {
		t.Fatal(err)
	}
	before, err := root.Lstat("app")
	if err != nil {
		t.Fatal(err)
	}
	if err := root.Rename("app", "moved"); err != nil {
		t.Fatal(err)
	}
	if err := root.Symlink("moved", "app"); err != nil {
		t.Skip(err)
	}
	child, err := root.OpenRoot("app")
	if err != nil {
		t.Fatal(err)
	}
	defer child.Close()
	if err := checkDirectoryChild(root, child, "app", before); !os.IsPermission(err) {
		t.Fatalf("expected rejection of replaced name, got %v", err)
	}
}
