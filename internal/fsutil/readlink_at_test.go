//go:build linux || darwin || freebsd || netbsd || openbsd

package fsutil

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestSearchOnlyOutputLookup(t *testing.T) {
	project := t.TempDir()
	gate := filepath.Join(project, "gate")
	parent := filepath.Join(gate, "inside")
	if err := os.MkdirAll(filepath.Join(parent, "shared"), 0700); err != nil {
		t.Fatal(err)
	}
	const target = "shared/../shared"
	if err := os.Symlink(target, filepath.Join(parent, "link")); err != nil {
		t.Skip(err)
	}
	if dirSearchFlag != unix.O_RDONLY {
		if err := os.Chmod(parent, 0111); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(parent, 0700)
	}
	if err := os.Chmod(gate, 0111); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(gate, 0700)
	root, err := os.OpenRoot(project)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for name, mode := range map[string]os.FileMode{"shared": os.ModeDir, "link": os.ModeSymlink} {
		info, err := LstatConfined(root, "gate/inside/"+name)
		if err != nil || info.Mode().Type() != mode || info.IsDir() != mode.IsDir() {
			t.Fatalf("wrong type for %s: %v, %v", name, info, err)
		}
	}
	if got, err := ReadlinkConfined(root, "gate/inside/link"); err != nil || got != target {
		t.Fatalf("got target %q, %v", got, err)
	}
	expected, err := os.Stat(parent)
	if err != nil {
		t.Fatal(err)
	}
	_, got, err := LookupSearchChild(root, "gate/inside", expected, "link")
	if err != nil || got != target {
		t.Fatalf("link under selected parent: %q, %v", got, err)
	}
	other, err := root.Stat(".")
	if err != nil {
		t.Fatal(err)
	}
	if _, got, err := LookupSearchChild(root, "gate/inside", other, "link"); !os.IsPermission(err) || got != "" {
		t.Fatalf("link under unverified parent: %q, %v", got, err)
	}
}
