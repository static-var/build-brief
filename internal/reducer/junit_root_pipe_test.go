//go:build linux || darwin

package reducer

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestRootedJUnitReportRejectsPipe(t *testing.T) {
	dir := t.TempDir()
	const name = "TEST-blocked.xml"
	path := filepath.Join(dir, name)
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	done := make(chan error, 1)
	go func() {
		_, _, err := readJUnitReport(path, rootedReport{root: root, rel: name})
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("accepted a named pipe as a report")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("waited for a pipe writer")
	}
}
