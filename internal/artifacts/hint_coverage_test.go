package artifacts

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHintCoverageRespectsPathBoundaries(t *testing.T) {
	parent := t.TempDir()
	project := filepath.Join(parent, "project")
	writeFile(t, filepath.Join(project, "app/build/libs/app.jar"), "jar")
	writeFile(t, filepath.Join(project, "app/build/libs-extra/app.apk"), "apk")
	writeFile(t, filepath.Join(parent, "outside.jar"), "outside")

	hints := []string{"../outside.jar", "app/build/libs/app.jar", "app/build/libs/../libs-extra/app.apk"}
	generated := FindGeneratedWithMetadata(project, time.Time{}, Snapshot{}, hints)
	available := FindAvailableWithMetadata(project, hints)
	for _, result := range []AvailableResult{{Artifacts: generated.Artifacts, Metadata: generated.Metadata}, available} {
		if result.Metadata.Discovered != 2 || result.Metadata.ErrorCount != 0 || result.Metadata.Truncated ||
			!containsArtifact(result.Artifacts, "JAR", "app/build/libs/app.jar") ||
			!containsArtifact(result.Artifacts, "APK", "app/build/libs-extra/app.apk") {
			t.Fatalf("unexpected artifact coverage: %+v", result)
		}
	}
}

func BenchmarkFindAvailableWithHints(b *testing.B) {
	project := b.TempDir()
	outputs := []string{"outputs/apk/app.apk", "outputs/bundle/app.aab", "outputs/aar/app.aar", "libs/app.jar",
		"distributions/dist.tar", "bin/lib.klib", "XCFrameworks/Core.xcframework/Info.plist"}
	var hints []string
	for i := range 64 {
		build := fmt.Sprintf("feature%02d/build", i)
		hints = append(hints, build+"/libs/app.jar")
		for _, output := range outputs {
			path := filepath.Join(project, build, output)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				b.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
				b.Fatal(err)
			}
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		got := FindAvailableWithMetadata(project, hints)
		if got.Metadata.Discovered != len(hints)*len(outputs) || got.Metadata.ErrorCount != 0 ||
			got.Metadata.HintsTruncated || len(got.Artifacts) != maxArtifactsReported {
			b.Fatalf("unexpected scan: %+v", got.Metadata)
		}
	}
}
