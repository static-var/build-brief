//go:build unix

package fsutil

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSearchChildRejectsDifferentParent(t *testing.T) {
	project := t.TempDir()
	for _, name := range []string{"original", "replacement"} {
		if err := os.MkdirAll(filepath.Join(project, name, "apk"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(project)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	expected, err := root.Stat("original")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"apk", "missing"} {
		child, err := OpenSearchChild(root, "replacement", name, expected)
		if child != nil || !os.IsPermission(err) {
			t.Errorf("accepted %q from a different parent: %v, %v", name, child, err)
		}
	}
}
