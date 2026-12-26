package artifacts

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// These systems support both search handles and readlinkat.
const searchOnlyLinks = runtime.GOOS == "linux" || runtime.GOOS == "android" ||
	runtime.GOOS == "darwin" || runtime.GOOS == "ios" || runtime.GOOS == "freebsd"

func TestKotlinOutputThroughSearchOnlyDirectory(t *testing.T) {
	for _, tc := range []struct {
		name     string
		absolute bool
	}{{"relative", false}, {"absolute", true}} {
		t.Run(tc.name, func(t *testing.T) {
			project := t.TempDir()
			build := filepath.Join(project, "app", "build")
			gate := filepath.Join(build, "gate")
			classes := filepath.Join(gate, "shared", "kotlin-classes")
			writeFile(t, filepath.Join(classes, "Existing.class"), "original")
			if err := os.Symlink("gate/via", filepath.Join(build, "tmp")); err != nil {
				t.Skip(err)
			}
			if err := os.Mkdir(filepath.Join(gate, "staging"), 0700); err != nil {
				t.Fatal(err)
			}
			to := "shared"
			if tc.absolute {
				to = gate + "/staging/../shared"
			}
			if err := os.Symlink(to, filepath.Join(gate, "via")); err != nil {
				t.Skip(err)
			}
			if err := os.Chmod(gate, 0111); err != nil {
				t.Skip(err)
			}
			defer os.Chmod(gate, 0700)
			if _, err := os.ReadDir(gate); !os.IsPermission(err) {
				t.Skip("requires search access without read access")
			}
			before := Capture(project)
			writeFile(t, filepath.Join(classes, "New.class"), "new")
			got := FindGeneratedWithMetadata(project, time.Now(), before, []string{"unrelated.jar"})
			if !searchOnlyLinks {
				if got.ClassCount != 0 {
					t.Fatalf("counted output through an unverified link: %+v", got)
				}
				return
			}
			if got.ClassCount != 1 {
				t.Fatalf("expected only the new Kotlin class, got %+v", got)
			}
		})
	}
}
