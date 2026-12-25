package artifacts

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOutputCountsIgnoreMatchingWorkingDirectoryNames(t *testing.T) {
	project := filepath.Join(t.TempDir(), "project")
	build := filepath.Join(project, "build")
	writeFile(t, filepath.Join(build, "classes", "pkg", "Stable.class"), "original")
	writeFile(t, filepath.Join(build, "generated", "src", "Stable.kt"), "original")
	before := Capture(project)
	writeFile(t, filepath.Join(build, "classes", "pkg", "New.class"), "new")
	writeFile(t, filepath.Join(build, "generated", "src", "New.kt"), "new")
	c := newArtifactCollector(project)
	c.pinHints()
	defer c.closeHints()
	if err := os.Rename(project, project+"-moved"); err != nil {
		t.Skip(err)
	}
	t.Chdir(t.TempDir())
	writeFile(t, "classes/pkg/Stable.class", "different class")
	writeFile(t, "generated/src/Stable.kt", "different source")
	writeFile(t, "pkg/Stable.class", "different class")
	writeFile(t, "src/Stable.kt", "different source")
	var classes, generated int
	scanBuildDir(build, project, time.Time{}, before, c, nil, &classes, &generated)
	if classes != 1 || generated != 1 {
		t.Fatalf("expected only new files from the original checkout, got %d classes and %d generated files", classes, generated)
	}
}

func TestKotlinClassesUnderLinkedTmp(t *testing.T) {
	for _, mode := range []string{"relative", "absolute", "linked-build", "external", "linked-leaf"} {
		t.Run(mode, func(t *testing.T) {
			project := t.TempDir()
			link := func(target, path string) {
				t.Helper()
				if err := os.Symlink(target, path); err != nil {
					t.Skip(err)
				}
			}
			build := filepath.Join(project, "build")
			if mode == "linked-build" {
				link("actual", build)
				build = filepath.Join(project, "actual")
			}
			if err := os.Mkdir(build, 0700); err != nil {
				t.Fatal(err)
			}

			scratch := filepath.Join(project, "scratch")
			target := "../scratch"
			out := "kotlin-classes"
			want := 1
			switch mode {
			case "absolute":
				target = scratch
			case "external":
				scratch = t.TempDir()
				target = scratch
				want = 0
			case "linked-leaf":
				out = "other"
				want = 0
			}
			link(target, filepath.Join(build, "tmp"))
			writeFile(t, filepath.Join(scratch, out, "main", "Main.class"), "kotlin")
			link("main", filepath.Join(scratch, out, "alias"))
			if mode == "linked-leaf" {
				link(out, filepath.Join(scratch, "kotlin-classes"))
			}
			got := FindGeneratedOrAvailable(project, time.Time{}, Snapshot{}, nil, nil)
			if got.ClassCount != want {
				t.Fatalf("got %d Kotlin classes, want %d", got.ClassCount, want)
			}
		})
	}
}
