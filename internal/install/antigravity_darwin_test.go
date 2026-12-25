//go:build darwin && !ios

package install

import (
	"os"
	"os/exec"
	"testing"
)

func TestAntigravityDirectoryACL(t *testing.T) {
	path := t.TempDir()
	root, err := os.OpenRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	grant := func(rule string) {
		t.Helper()
		if out, err := exec.Command("/bin/chmod", "+a", rule, path).CombinedOutput(); err != nil {
			t.Fatalf("set ACL: %v: %s", err, out)
		}
	}
	grant("everyone deny delete_child")
	grant("everyone allow list")
	if _, err := pluginDirectoryInfo(root); err != nil {
		t.Fatalf("read-only ACL: %v", err)
	}
	grant("everyone allow add_file")
	if _, err := pluginDirectoryInfo(root); err == nil {
		t.Fatal("accepted a directory with a write grant")
	}
}
