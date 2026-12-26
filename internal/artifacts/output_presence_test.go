package artifacts

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestLargeBuildListingStillScansAllOutputs(t *testing.T) {
	project := t.TempDir()
	build := filepath.Join(project, "build")
	for i := range 260 {
		writeFile(t, filepath.Join(build, fmt.Sprintf("file%d", i)), "")
	}
	writeFile(t, filepath.Join(build, "libs", "lib.jar"), "jar")
	writeFile(t, filepath.Join(build, "classes", "Source.class"), "java")
	snapshot := Capture(project)
	if len(snapshot.ClassEntries) != 1 || len(snapshot.ArtifactEntries) != 1 {
		t.Fatal("incomplete snapshot")
	}
	result := FindGeneratedOrAvailable(project, time.Time{}, Snapshot{}, nil, nil)
	if len(result.Artifacts) != 1 || result.ClassCount != 1 || result.Metadata.ErrorCount != 0 {
		t.Fatalf("incomplete scan: %+v", result)
	}
}
