package artifacts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFallbackKeepsOriginalCheckout(t *testing.T) {
	for _, mode := range []string{"cached", "scoped retry"} {
		t.Run(mode, func(t *testing.T) {
			project := filepath.Join(t.TempDir(), "project")
			writeFile(t, filepath.Join(project, "build", "libs", "original.jar"), "original")
			c := newArtifactCollector(project)
			c.pinHints()
			defer c.closeHints()
			if c.hintRoot == nil {
				t.Fatal("could not pin project")
			}
			scope := []string{"app"}
			c.available = c.fallbackCollector(scope)
			result := GeneratedResult{ClassCount: 3, CodegenCount: 1, Metadata: ScanMetadata{
				SnapshotTruncated: true, HintsTruncated: true, Truncated: true,
			}}
			if mode == "scoped retry" {
				result.Metadata.ErrorCount = 1
				result.Metadata.Errors = []string{"earlier build error"}
				result.Metadata.ErrorBytes = int64(len(result.Metadata.Errors[0]))
			}
			if err := os.Rename(project, project+"-old"); err != nil {
				t.Skip(err)
			}
			writeFile(t, filepath.Join(project, "other", "build", "libs", "only.jar"), "replacement")
			got := c.withAvailable(result, nil, scope)
			if len(got.Artifacts) != 0 || got.Metadata.ErrorCount == 0 || !got.Metadata.Truncated || got.ClassCount != 0 || got.CodegenCount != 0 {
				t.Fatalf("returned results after a checkout change: %+v", got)
			}
			meta := got.Metadata
			if !meta.SnapshotTruncated || !meta.HintsTruncated || meta.Discovered != 0 || meta.Reported != 0 || meta.Skipped != 0 {
				t.Errorf("lost diagnostics or retained artifact totals: %+v", meta)
			}
			if mode == "scoped retry" && (meta.ErrorCount < 2 || len(meta.Errors) < 2 || meta.Errors[0] != "earlier build error" || !strings.Contains(meta.Errors[len(meta.Errors)-1], "project directory changed")) {
				t.Errorf("lost or reordered scan errors: %+v", meta)
			}
		})
	}
}

func TestRejectedUnscopedRetryKeepsEveryDiagnostic(t *testing.T) {
	generated := ScanMetadata{HintsTruncated: true, ErrorCount: 1, Errors: []string{"first"}}
	scoped := ScanMetadata{SnapshotTruncated: true, Discovered: 3, Reported: 2, Skipped: 1, ErrorCount: 1, Errors: []string{"second"}}
	retry := ScanMetadata{Truncated: true, ErrorCount: 1, Errors: []string{"changed"}}
	got := rejectedFallback(generated, scoped, retry).Metadata
	if strings.Join(got.Errors, ",") != "first,second,changed" || got.ErrorCount != 3 || got.ErrorBytes != 18 || !got.HintsTruncated || !got.SnapshotTruncated || !got.Truncated || got.Discovered != 0 || got.Reported != 0 || got.Skipped != 0 {
		t.Fatalf("unexpected retry metadata: %+v", got)
	}
}

func TestAssemblyFallbackUsesLinkedBuildWithoutTrustingOtherHints(t *testing.T) {
	project := t.TempDir()
	module := filepath.Join(project, "app")
	if err := os.Mkdir(module, 0700); err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	writeFile(t, filepath.Join(target, "libs", "release.jar"), "output")
	writeFile(t, filepath.Join(target, "custom", "extra.jar"), "ignored")
	if err := os.Symlink(target, filepath.Join(module, "build")); err != nil {
		t.Skip(err)
	}
	snapshot := Capture(project)
	for _, hints := range [][]string{nil, {"app/build/custom/extra.jar"}} {
		got := FindGeneratedOrAvailable(project, time.Now(), snapshot, hints, []string{"app"})
		if got.Metadata.ErrorCount != 0 || len(got.Artifacts) != 1 || got.Artifacts[0].Path != "app/build/libs/release.jar" || got.Artifacts[0].SizeBytes != 6 {
			t.Fatalf("unexpected linked fallback: %+v", got)
		}
	}
}
