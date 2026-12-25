package artifacts

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

type unreadablePackageEntry struct{ fs.DirEntry }

func (unreadablePackageEntry) Info() (fs.FileInfo, error) { return nil, fs.ErrPermission }

func TestMetadataErrorsAreLimitedToPackageCandidates(t *testing.T) {
	project := t.TempDir()
	writeFile(t, filepath.Join(project, "library.jar"), "jar")
	writeFile(t, filepath.Join(project, "support.o"), "object")
	entries, err := os.ReadDir(project)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		var readErr error
		_, _, ok := buildArtifact(filepath.Join(project, entry.Name()), unreadablePackageEntry{entry}, project, func(_ string, err error) {
			readErr = err
		})
		if ok || (readErr == fs.ErrPermission) != (entry.Name() == "library.jar") {
			t.Errorf("%s: accepted %v, metadata error %v", entry.Name(), ok, readErr)
		}
	}
}

func BenchmarkCaptureMixedPackagingFiles(b *testing.B) {
	project := b.TempDir()
	for module := range 8 {
		dir := filepath.Join(project, fmt.Sprintf("lib%d", module), "build", "bin", "macosArm64", "releaseExecutable")
		if err := os.MkdirAll(dir, 0755); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "program.kexe"), []byte("binary"), 0600); err != nil {
			b.Fatal(err)
		}
		for i := range 256 {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("object-%03d.o", i)), nil, 0600); err != nil {
				b.Fatal(err)
			}
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		snapshot := Capture(project)
		if len(snapshot.ArtifactEntries) != 8 || snapshot.Metadata.Truncated() {
			b.Fatalf("expected eight complete entries, got %d, %+v", len(snapshot.ArtifactEntries), snapshot.Metadata)
		}
	}
}
