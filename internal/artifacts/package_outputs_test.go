package artifacts

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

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
