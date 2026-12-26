package artifacts

import (
	"slices"
	"testing"
)

func TestHintIndexNormalizesWholeExtension(t *testing.T) {
	index := buildHintExtensionIndex([]string{".ZIP", ".Tar.GZ", ".TAR"})
	if !slices.Equal(index['z'], []string{".zip"}) || !slices.Equal(index['t'], []string{".tar.gz", ".tar"}) {
		t.Fatalf("mixed case extension buckets: %v, %v", index['z'], index['t'])
	}
}
