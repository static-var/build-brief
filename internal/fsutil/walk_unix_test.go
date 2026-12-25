//go:build unix

package fsutil

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestWalkConfinedFilesUsesDirectoryMetadata(t *testing.T) {
	project := t.TempDir()
	t.Chdir(t.TempDir())
	writeWalkFile(t, filepath.Join(project, "classes/main/App.class"), "source")
	writeWalkFile(t, "main/App.class", "wrong")
	root, err := os.OpenRoot(project)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	var seen []string
	WalkConfinedFiles(root, "classes", func(path string, info os.FileInfo) {
		if info.Size() != 6 {
			t.Errorf("wrong metadata for %q: %d bytes", path, info.Size())
		}
		seen = append(seen, path)
	})
	if len(seen) != 1 || seen[0] != "main/App.class" {
		t.Fatalf("missing original file: %q", seen)
	}
}

func TestDeepOutputWalkKeepsOriginalRoot(t *testing.T) {
	for _, mode := range []string{"path", "confined"} {
		t.Run(mode, func(t *testing.T) {
			project, external := t.TempDir(), t.TempDir()
			output := filepath.Join(project, "classes")
			prefix := strings.Repeat("d/", 32)
			if runtime.GOOS == "linux" {
				prefix += "native-\xff/"
			}
			want := make(map[string]bool)
			for _, branch := range []string{"one", "two"} {
				for _, child := range []string{"a", "b"} {
					path := branch + "/" + prefix + child + "/App.class"
					want[path] = true
					writeWalkFile(t, filepath.Join(output, path), "source")
					writeWalkFile(t, filepath.Join(external, path), "outside")
				}
			}
			visit := func(path string, info os.FileInfo) {
				if !want[path] || info.Size() != 6 {
					t.Errorf("unexpected output at %q, size %d", path, info.Size())
				}
				if len(want) == 4 {
					if err := os.Rename(output, output+"-old"); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(external, output); err != nil {
						t.Fatal(err)
					}
				}
				delete(want, path)
			}
			if mode == "path" {
				WalkFiles(output, visit)
			} else {
				root, err := os.OpenRoot(project)
				if err != nil {
					t.Fatal(err)
				}
				defer root.Close()
				WalkConfinedFiles(root, "classes", visit)
			}
			if len(want) != 0 {
				t.Errorf("missing original files: %v", want)
			}
		})
	}
}

func writeWalkFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}
