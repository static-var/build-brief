//go:build unix

package artifacts

import (
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"build-brief/internal/fsutil"
)

func TestReadDirUnsortedRejectsFIFOWithoutBlocking(t *testing.T) {
	fifoPath := filepath.Join(t.TempDir(), "fake-build")
	if err := unix.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := fsutil.ReadDirUnsorted(fifoPath); err == nil {
		t.Fatalf("expected fsutil.ReadDirUnsorted on FIFO to return an error immediately")
	}
	if p := inspectOutputs(nil, fifoPath); p != nil {
		t.Fatalf("expected no output listing for a FIFO")
	}
}
