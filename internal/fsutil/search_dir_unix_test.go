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
	if alias, err := dir.Lstat("via"); err != nil || alias.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("missing intermediate link: %v, %v", alias, err)
	}
	if link, err := dir.Readlink("via"); !os.IsPermission(err) && (err != nil || link != "outputs") {
		t.Fatalf("unexpected link target: %q, %v", link, err)
	}
	if other, err := dir.OpenDir("via/apk"); other != nil || err == nil {
		t.Fatalf("unverified alias treated as an absent or valid output: %v, %v", other, err)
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
