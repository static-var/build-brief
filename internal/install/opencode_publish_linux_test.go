//go:build linux && !android

package install

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestOpenCodeRejectsNoexecUpgrade(t *testing.T) {
	var fs unix.Statfs_t
	if err := unix.Statfs("/dev/shm", &fs); err != nil || fs.Flags&unix.ST_NOEXEC == 0 {
		t.Skip("requires a noexec mount at /dev/shm")
	}
	base, err := os.MkdirTemp("/dev/shm", "build-brief-test-")
	if err != nil {
		t.Skipf("requires writable shared memory: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	config, err := openPluginDir(base, ".")
	if err != nil {
		t.Fatal(err)
	}
	defer config.close()
	plugins, err := config.child("plugins")
	if err != nil {
		t.Fatal(err)
	}
	defer plugins.root.Close()
	dir := filepath.Join(base, ".build-brief")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	helper := filepath.Join(dir, "build-brief-ABCDEFGHIJKLMNOPQRSTUVWXYZ")
	if err := os.WriteFile(helper, []byte("previous"), 0700); err != nil {
		t.Fatal(err)
	}
	old := []byte(openCodePluginSource(helper))
	err = publishOpenCodePlugin(config, plugins, base, "build-brief.ts", old)
	if err == nil || !strings.Contains(err.Error(), "noexec") {
		t.Fatalf("expected a noexec diagnostic, got %v", err)
	}
	if got, err := os.ReadFile(helper); err != nil || string(got) != "previous" {
		t.Fatalf("changed the previous helper: %v", err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatalf("unexpected files after failure: %v, %v", files, err)
	}
}
