//go:build darwin && !ios

package install

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOpenCodeVerifiesMappedImage(t *testing.T) {
	f, err := openRunningImage()
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	replacement, err := os.Create(filepath.Join(t.TempDir(), "other"))
	if err != nil {
		t.Fatal(err)
	}
	defer replacement.Close()
	if err := verifyRunningImage(replacement); err == nil {
		t.Fatal("accepted a different executable")
	}
}
