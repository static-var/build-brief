package artifacts

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestParallelArtifactScanMatchesSequentialDeterministically(t *testing.T) {
	project := t.TempDir()
	baseTime := time.Now().Add(-time.Hour).Truncate(time.Second)

	for m := 0; m < 28; m++ {
		mod := filepath.Join(project, fmt.Sprintf("module%02d", m))
		jar := filepath.Join(mod, "build", "libs", fmt.Sprintf("mod%02d.jar", m))
		cls := filepath.Join(mod, "build", "classes", "java", "main", "A.class")
		gen := filepath.Join(mod, "build", "generated", "source", "G.java")
		for _, p := range []string{jar, cls, gen} {
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("payload"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(p, baseTime, baseTime); err != nil {
				t.Fatal(err)
			}
		}
	}

	snap := Capture(project)
	if snap.Metadata.ArtifactEntries.Discovered != 28 || snap.Metadata.ClassEntries.Discovered != 28 || snap.Metadata.CodegenEntries.Discovered != 28 {
		t.Fatalf("unexpected snapshot counts: %+v", snap.Metadata)
	}

	// Update every module so discovered > maxArtifactsReported (20) triggers truncation merge.
	start := time.Now().Add(time.Second)
	for m := 0; m < 28; m++ {
		mod := filepath.Join(project, fmt.Sprintf("module%02d", m))
		for _, rel := range []string{
			filepath.Join("build", "libs", fmt.Sprintf("mod%02d.jar", m)),
			filepath.Join("build", "classes", "java", "main", "A.class"),
			filepath.Join("build", "generated", "source", "G.java"),
		} {
			p := filepath.Join(mod, rel)
			if err := os.WriteFile(p, []byte("updated-payload"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(p, start, start); err != nil {
				t.Fatal(err)
			}
		}
	}

	first := FindGeneratedWithMetadata(project, start, snap, nil)
	if first.Metadata.Discovered != 28 || len(first.Artifacts) != maxArtifactsReported || !first.Metadata.Truncated {
		t.Fatalf("unexpected generated result: discovered=%d len=%d truncated=%v", first.Metadata.Discovered, len(first.Artifacts), first.Metadata.Truncated)
	}
	if first.ClassCount != 28 || first.CodegenCount != 28 {
		t.Fatalf("expected 28 changed classes and codegen, got class=%d codegen=%d", first.ClassCount, first.CodegenCount)
	}

	for i := 0; i < 5; i++ {
		next := FindGeneratedWithMetadata(project, start, snap, nil)
		if !reflect.DeepEqual(first, next) {
			t.Fatalf("non-deterministic FindGeneratedWithMetadata on iteration %d", i)
		}
	}

	availFirst := FindAvailableWithMetadata(project, nil)
	if availFirst.Metadata.Discovered != 28 || len(availFirst.Artifacts) != maxArtifactsReported || !availFirst.Metadata.Truncated {
		t.Fatalf("unexpected available result: %+v", availFirst.Metadata)
	}
	for i := 0; i < 5; i++ {
		availNext := FindAvailableWithMetadata(project, nil)
		if !reflect.DeepEqual(availFirst, availNext) {
			t.Fatalf("non-deterministic FindAvailableWithMetadata on iteration %d", i)
		}
	}
}
