package artifacts

import (
	"os"
	"path/filepath"
	"testing"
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
			result := GeneratedResult{ClassCount: 3, CodegenCount: 1}
			if mode == "scoped retry" {
				result.Metadata.ErrorCount = 1
			}
			if err := os.Rename(project, project+"-old"); err != nil {
				t.Skip(err)
			}
			writeFile(t, filepath.Join(project, "other", "build", "libs", "only.jar"), "replacement")
			got := c.withAvailable(result, nil, scope)
			if len(got.Artifacts) != 0 || got.Metadata.ErrorCount == 0 || !got.Metadata.Truncated || got.ClassCount != 0 || got.CodegenCount != 0 {
				t.Fatalf("returned results after a checkout change: %+v", got)
			}
		})
	}
}
