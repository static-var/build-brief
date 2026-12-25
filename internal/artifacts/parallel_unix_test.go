//go:build unix

package artifacts

import (
	"path/filepath"
	"syscall"
	"testing"
)

func TestReadDirUnsortedRejectsFIFOWithoutBlocking(t *testing.T) {
	fifoPath := filepath.Join(t.TempDir(), "fake-build")
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readDirUnsorted(fifoPath); err == nil {
		t.Fatalf("expected readDirUnsorted on FIFO to return an error immediately")
	}
	if p := inspectBuildDir(fifoPath); p.checked {
		t.Fatalf("expected inspectBuildDir on FIFO not to mark checked")
	}
}
