//go:build unix

package fsutil

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestStatConfinedFileNeedsOnlySearchPermission(t *testing.T) {
	dir := t.TempDir()
	build := filepath.Join(dir, "project", "build")
	outputs := filepath.Join(build, "outputs")
	if err := os.MkdirAll(outputs, 0700); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(outputs, "out.jar")
	if err := os.WriteFile(archive, []byte("build"), 0); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink("project", alias); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("out.jar", filepath.Join(outputs, "linked.jar")); err != nil {
		t.Fatal(err)
	}
	if dirSearchFlag != unix.O_RDONLY {
		if err := os.Chmod(outputs, 0111); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(outputs, 0700) })
	}
	if err := os.Chmod(build, 0111); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(build, 0700) })
	want, err := os.Lstat(archive)
	if err != nil {
		t.Fatal(err)
	}
	for _, project := range []string{filepath.Dir(build), alias} {
		t.Run(filepath.Base(project), func(t *testing.T) {
			root, err := os.OpenRoot(project)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			info, err := StatConfinedFile(root, "build/outputs/out.jar")
			if err != nil || info == nil || !SameFile(want, info) || !SameFile(info, want) || info.Size() != 5 ||
				!info.ModTime().Equal(want.ModTime()) || info.Mode() != want.Mode() || info.Name() != want.Name() {
				t.Fatalf("stat unreadable archive: %v, %v", info, err)
			}
			if info, _ := StatConfinedFile(root, "build/outputs/linked.jar"); info != nil {
				t.Fatal("followed a final symlink")
			}
		})
	}
}

func TestStatConfinedFileUsesPinnedProjectAfterReplacement(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"original", "replacement"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name, "out.jar"), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink("original", alias); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(alias)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("replacement", alias); err != nil {
		t.Fatal(err)
	}
	want, err := os.Lstat(filepath.Join(dir, "original", "out.jar"))
	if err != nil {
		t.Fatal(err)
	}
	info, err := StatConfinedFile(root, "out.jar")
	if err != nil || !SameFile(want, info) || info.Size() != int64(len("original")) {
		t.Fatalf("expected original file after alias replacement, got %v, %v", info, err)
	}
	again, err := StatConfinedFile(root, "out.jar")
	if err != nil || !SameFile(info, again) {
		t.Fatalf("lost original file identity: %v, %v", again, err)
	}
	other, err := os.Lstat(filepath.Join(alias, "out.jar"))
	if err != nil || SameFile(info, other) {
		t.Fatalf("expected a different file at the replacement path, got %v, %v", other, err)
	}
}
