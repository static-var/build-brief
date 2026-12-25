//go:build linux || darwin

package reducer

import (
	"bytes"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestRootedJUnitReportRejectsPipe(t *testing.T) {
	project := t.TempDir()
	dir := filepath.Join(project, "app", "build", "test-results", "test")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	const name = "TEST-blocked.xml"
	path := filepath.Join(dir, name)
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	inv := analyzeSemanticInvocation([]string{"test"})
	inv.observeTask("> Task :app:test")
	roots := &checkoutRoot{}
	defer roots.close()
	sel := selectJUnitReportFilesWithRoot(project, time.Now().Add(-time.Minute), false, inv, roots)
	if len(sel.files) != 1 {
		t.Fatalf("missing pipe candidate: %+v", sel)
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := readJUnitReport(sel.rootedFiles[path], new(bytes.Buffer))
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
