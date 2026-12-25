//go:build linux || darwin

package reducer

import (
	"bytes"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestJUnitReportRejectsPipeWithoutWriter(t *testing.T) {
	pipe := filepath.Join(t.TempDir(), "TEST-result.xml")
	if err := syscall.Mkfifo(pipe, 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := readJUnitReport(pipe, new(bytes.Buffer))
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("accepted a pipe as a test report")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("opening a test report waited for a pipe writer")
	}
}
