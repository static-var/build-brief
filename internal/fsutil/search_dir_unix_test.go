//go:build unix

package fsutil

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestSearchDirectoryWithoutSearchFlag(t *testing.T) {
	project := t.TempDir()
	build := filepath.Join(project, "app/build")
	path := filepath.Join(build, "outputs/apk")
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("outputs", filepath.Join(build, "via")); err != nil {
		t.Skip(err)
	}
	if err := os.WriteFile(filepath.Join(build, "file"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(build, 0111); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(build, 0700)
	if _, err := os.ReadDir(build); !os.IsPermission(err) {
		t.Skip("requires a directory with search but no read access")
	}
	root, err := os.OpenRoot(project)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	before, err := root.Lstat("app/build")
	if err != nil {
		t.Fatal(err)
	}
	dir, err := openSearchDirectory(root, "app/build", before, unix.O_RDONLY)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if alias, err := dir.Lstat("via"); alias != nil || !os.IsPermission(err) {
		t.Fatalf("read metadata through an unpinned parent: %v, %v", alias, err)
	}
	if link, err := dir.Readlink("via"); link != "" || !os.IsPermission(err) {
		t.Fatalf("read link through an unpinned parent: %q, %v", link, err)
	}
	for _, name := range []string{"via/apk", "file/apk", "missing", "missing/apk"} {
		if other, err := dir.OpenDir(name); other != nil || !os.IsPermission(err) {
			t.Fatalf("unverified prefix %q treated as absent or valid: %v, %v", name, other, err)
		}
	}
	if other, err := dir.OpenDir("outputs/missing"); other != nil || err != nil {
		t.Fatalf("missing child under a verified directory: %v, %v", other, err)
	}
	expected, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	child, err := dir.OpenDir("outputs/apk")
	if err != nil || child == nil {
		t.Fatalf("missing accessible output: %v", err)
	}
	defer child.Close()
	got, err := child.Stat()
	if err != nil || !os.SameFile(expected, got) {
		t.Fatalf("wrong output directory: %v, %v", got, err)
	}
	if err := os.Rename(build, build+"-old"); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(build+"-old", 0700)
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	if other, err := dir.OpenDir("outputs/apk"); other != nil || err == nil {
		t.Fatalf("accepted a changed parent: %v, %v", other, err)
	}
}
