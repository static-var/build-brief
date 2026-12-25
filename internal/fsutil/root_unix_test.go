//go:build unix

package fsutil

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConfinedDirectoryKeepsPinnedProject(t *testing.T) {
	project := filepath.Join(t.TempDir(), "app")
	if err := os.MkdirAll(filepath.Join(project, "build", "test-results"), 0700); err != nil {
		t.Fatal(err)
	}
	r, err := os.OpenRoot(project)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	before, err := r.Stat("build/test-results")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(project, project+"-moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(project, "build", "test-results"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []os.FileMode{0700, 0111} {
		build := filepath.Join(project+"-moved", "build")
		if err := os.Chmod(build, mode); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(build, 0700) })
		got, err := OpenConfinedDirectory(r, "build/test-results")
		if err != nil || got == nil {
			t.Fatalf("mode %o: directory lost: %v", mode, err)
		}
		after, err := got.Stat(".")
		got.Close()
		if err != nil || !os.SameFile(before, after) {
			t.Fatalf("mode %o: reopened a different directory", mode)
		}
	}
}

func TestDirectoryLookupWithoutFDPath(t *testing.T) {
	project := t.TempDir()
	build := filepath.Join(project, "build")
	path := filepath.Join(build, "test-results")
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	r, err := os.OpenRoot(project)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	h, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if err := os.Chmod(build, 0111); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(build, 0700) })
	got, err := reopenWithoutFDPath(r, "build/test-results", h)
	if err != nil {
		t.Fatal(err)
	}
	got.Close()
	if err := os.Chmod(build, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if got, err := reopenWithoutFDPath(r, "build/test-results", h); got != nil || !os.IsPermission(err) {
		t.Fatalf("accepted replacement directory: %v, %v", got, err)
	}
}
