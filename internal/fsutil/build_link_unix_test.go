//go:build unix

package fsutil

import (
	"errors"
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestLongBuildTargetWithoutFDPath(t *testing.T) {
	project, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer project.Close()
	if err := project.Mkdir("module", 0700); err != nil {
		t.Fatal(err)
	}
	handle, err := project.Open("module")
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()

	// The target fits on its own, but prepending the project name exceeds PATH_MAX.
	const step = "../module/"
	target := strings.Repeat(step, (unix.PathMax-2)/len(step)) + "."
	rel := "module/" + target
	child, err := reopenBuildTarget(project, rel, handle)
	if err != nil {
		t.Fatalf("reopen long build link: %v", err)
	}
	child.Close()

	if err := project.Rename("module", "original"); err != nil {
		t.Fatal(err)
	}
	if err := project.Mkdir("module", 0700); err != nil {
		t.Fatal(err)
	}
	if child, err := reopenBuildTarget(project, rel, handle); child != nil || !errors.Is(err, os.ErrPermission) {
		t.Fatalf("accepted replacement build directory: %v, %v", child, err)
	}
}

func TestLongBuildTargetPreservesVerificationError(t *testing.T) {
	project, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer project.Close()
	for _, path := range []string{"actual", "actual/nested", "actual/out"} {
		if err := project.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := project.Symlink("actual/nested", "hop"); err != nil {
		t.Skip(err)
	}
	const target = "hop/../out"
	handle, err := project.Open(target)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	rel := strings.Repeat("./", (unix.PathMax-len(target)-1)/2) + target
	// Cleaning the link and parent step selects "out" instead of "actual/out".
	for _, mode := range []string{"missing", "file"} {
		t.Run(mode, func(t *testing.T) {
			if mode == "file" {
				if err := project.WriteFile("out", nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if child, err := reopenBuildTarget(project, rel, handle); child != nil || !errors.Is(err, unix.ENAMETOOLONG) {
				t.Fatalf("lost the original path error: %v, %v", child, err)
			}
		})
	}
}
