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

func TestHintsRetrySkippedOutputLinks(t *testing.T) {
	for _, link := range []string{"app/build/libs", "app/build/libs/linked"} {
		t.Run(link, func(t *testing.T) {
			project := t.TempDir()
			target := filepath.Join(project, "app", "archives")
			writeFile(t, filepath.Join(target, "app.jar"), "jar")
			writeFile(t, filepath.Join(target, "unlisted.jar"), "unlisted")
			writeFile(t, filepath.Join(target, "Kit.framework", "Nested.xcframework", "Info.plist"), "kit")
			dest := filepath.Join(project, link)
			if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
				t.Fatal(err)
			}
			rel, err := filepath.Rel(filepath.Dir(dest), target)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(rel, dest); err != nil {
				t.Skip(err)
			}
			outside := t.TempDir()
			writeFile(t, filepath.Join(outside, "outside.jar"), "outside")
			if err := os.Symlink(outside, filepath.Join(target, "escape")); err != nil {
				t.Skip(err)
			}
			hints := []string{link + "/app.jar", link + "/Kit.framework/Nested.xcframework", link + "/escape/outside.jar"}
			generated := FindGeneratedWithMetadata(project, time.Time{}, Snapshot{}, hints)
			available := FindAvailableWithMetadata(project, hints)
			for _, got := range []AvailableResult{{Artifacts: generated.Artifacts, Metadata: generated.Metadata}, available} {
				if got.Metadata.Discovered != 2 || got.Metadata.ErrorCount != 0 ||
					!containsArtifact(got.Artifacts, "JAR", link+"/app.jar") ||
					!containsArtifact(got.Artifacts, "FRAMEWORK", link+"/Kit.framework") {
					t.Fatalf("expected only the hinted local outputs: %+v", got)
				}
			}
		})
	}
}

func TestScopedBundleRetryKeepsHintSpelling(t *testing.T) {
	if filepath.Separator != '\\' {
		t.Skip("requires case-insensitive path comparison on Windows")
	}
	project := t.TempDir()
	const outer = "app/build/libs/Kit.framework"
	nested := filepath.Join(project, outer, "Nested.xcframework")
	writeFile(t, filepath.Join(nested, "Info.plist"), "kit")
	c := newScopedArtifactCollector(project, []string{"app"})
	c.pinHints()
	defer c.closeHints()
	hints := []string{nested}
	c.setCoverage(filepath.Join(project, "APP/build/libs/Kit.framework"), hints, false)
	addAvailableHintArtifact(hints[0], project, c)
	if !containsArtifact(c.artifacts, "FRAMEWORK", outer) {
		t.Fatalf("retry changed the hint spelling or scope: %v, %+v", hints, c.artifacts)
	}
}
