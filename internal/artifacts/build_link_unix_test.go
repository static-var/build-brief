//go:build unix

package artifacts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestLongBuildTargetWithoutFDPath(t *testing.T) {
	project := t.TempDir()
	module := filepath.Join(project, "module")
	writeFile(t, filepath.Join(module, "app.jar"), "original")
	c := newArtifactCollector(project)
	c.pinHints()
	defer c.closeHints()

	// The target fits on its own, but the complete pathname exceeds PATH_MAX.
	const step = "../module/"
	target := strings.Repeat(step, (unix.PathMax-2)/len(step)) + "."
	link, err := c.openBuildLink("module/build", target)
	if err != nil {
		t.Fatal(err)
	}
	defer link.close()
	if err := os.Rename(module, module+"-old"); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(module, "app.jar"), "replacement")
	if data, err := link.root.ReadFile("app.jar"); err != nil || string(data) != "original" {
		t.Fatalf("lost the selected build directory: %q, %v", data, err)
	}
}

func TestLongBuildTargetPreservesParentSteps(t *testing.T) {
	parent := t.TempDir()
	project := filepath.Join(parent, "checkout")
	writeFile(t, filepath.Join(parent, "actual/out/app.jar"), "original")
	if err := os.MkdirAll(filepath.Join(parent, "actual/nested"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../actual/nested", filepath.Join(project, "hop")); err != nil {
		t.Skip(err)
	}
	c := newArtifactCollector(project)
	c.pinHints()
	defer c.closeHints()
	const target = "hop/../out"
	rel := strings.Repeat("./", (unix.PathMax-len(target)-1)/2) + target
	for _, mode := range []string{"missing", "file"} {
		t.Run(mode, func(t *testing.T) {
			if mode == "file" {
				writeFile(t, filepath.Join(project, "out"), "wrong")
			}
			link, err := c.openBuildLink("build", rel)
			if err != nil {
				t.Fatal(err)
			}
			defer link.close()
			if got, err := link.root.ReadFile("app.jar"); err != nil || string(got) != "original" {
				t.Fatalf("lost the target after a parent step: %q, %v", got, err)
			}
		})
	}
}
