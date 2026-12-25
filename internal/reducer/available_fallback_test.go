package reducer

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"build-brief/internal/artifacts"
	"build-brief/internal/runner"
)

func TestWarmAssemblyDropsFallbackWhenAnotherModuleChanges(t *testing.T) {
	project := t.TempDir()
	for i := range 25 {
		writeGeneratedFile(t, filepath.Join(project, "app", "build", "libs", fmt.Sprintf("app-%02d.jar", i)), "jar")
	}
	writeGeneratedFile(t, filepath.Join(project, "app/custom/special.apk"), "apk")
	hints := []string{"app/build/libs/app-24.jar", "app/custom/special.apk"}
	invocation := analyzeSemanticInvocation([]string{":app:assemble"})
	result := runner.Result{StartTime: time.Now().Add(time.Hour), ArtifactSnapshot: artifacts.Capture(project)}
	scan := func() Summary {
		summary := Summary{Success: true}
		warnings := newBoundedStringCollector(maxWarnings, maxSummaryCollectionBytes, true)
		enrichWithArtifacts(project, result, invocation, &summary, hints, warnings)
		return summary
	}
	warm := scan()
	if warm.ArtifactScan == nil || warm.ArtifactScan.Discovered != 26 || !warm.ArtifactScan.Truncated ||
		!containsArtifact(warm.Artifacts, "APK", "app/custom/special.apk") {
		t.Fatalf("expected scoped existing files and the custom hint, got %+v, %+v", warm.ArtifactScan, warm.Artifacts)
	}
	writeGeneratedFile(t, filepath.Join(project, "service/build/libs/new.jar"), "jar")
	current := scan()
	if current.ArtifactScan == nil || current.ArtifactScan.Discovered != 1 || current.ArtifactScan.Truncated ||
		len(current.Artifacts) != 1 || current.Artifacts[0].Path != "service/build/libs/new.jar" {
		t.Fatalf("existing files or their limits leaked into generated output: %+v, %+v", current.ArtifactScan, current.Artifacts)
	}
}

func BenchmarkWarmAssemblyArtifacts(b *testing.B) {
	project := b.TempDir()
	for i := range 48 {
		dir := filepath.Join(project, fmt.Sprintf("lib%03d", i), "build", "libs")
		if err := os.MkdirAll(dir, 0755); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "lib.jar"), []byte("jar"), 0600); err != nil {
			b.Fatal(err)
		}
	}
	before := artifacts.Capture(project)
	result := runner.Result{StartTime: time.Now(), ArtifactSnapshot: before}
	invocation := analyzeSemanticInvocation([]string{":lib041:assemble"})
	b.ReportAllocs()
	for b.Loop() {
		summary := Summary{Success: true}
		warnings := newBoundedStringCollector(maxWarnings, maxSummaryCollectionBytes, true)
		enrichWithArtifacts(project, result, invocation, &summary, nil, warnings)
		if len(summary.Artifacts) != 1 || summary.Artifacts[0].Path != "lib041/build/libs/lib.jar" ||
			summary.ArtifactScan == nil || summary.ArtifactScan.Discovered != 1 || summary.ArtifactScan.ErrorCount != 0 {
			b.Fatalf("unexpected scoped result: %+v, %+v", summary.ArtifactScan, summary.Artifacts)
		}
	}
}
