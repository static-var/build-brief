package artifacts

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestHintWalkNativeNames(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows uses UTF-16 filenames")
	}
	dir := filepath.Join(t.TempDir(), "Kit.framework")
	sub := "ios-\xff"
	if err := os.MkdirAll(filepath.Join(dir, sub), 0700); err != nil {
		t.Skipf("filesystem cannot store non-UTF-8 names: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, sub)); err != nil {
		t.Skipf("filesystem cannot look up non-UTF-8 names: %v", err)
	}
	writeFile(t, filepath.Join(dir, sub, "Kit"), "binary")
	h := pinnedWalkHint(t, dir)
	var got []string
	err := h.walkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		got = append(got, path)
		return err
	})
	want := []string{dir, filepath.Join(dir, sub), filepath.Join(dir, sub, "Kit")}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("got %q, %v, want %q", got, err, want)
	}
}

func TestHintWalkRejectsSwappedLink(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Kit.framework")
	writeFile(t, filepath.Join(dir, "a", "Kit"), "file")
	writeFile(t, filepath.Join(dir, "b", "Kit"), "other")
	h := pinnedWalkHint(t, dir)
	var got []string
	err := h.walkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			got = append(got, "error")
			return nil
		}
		got = append(got, entry.Name())
		if entry.Name() == "a" {
			if err := os.Rename(path, path+"-old"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("b", path); err != nil {
				t.Skip(err)
			}
		}
		return nil
	})
	want := []string{"Kit.framework", "a", "error", "b", "Kit"}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("got %q, %v, want %q", got, err, want)
	}
}

func pinnedWalkHint(t *testing.T, dir string) *directHint {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	info, err := root.Stat(".")
	if err != nil {
		t.Fatal(err)
	}
	return &directHint{root: root, info: info}
}
