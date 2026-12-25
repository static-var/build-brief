//go:build darwin || linux

package fsutil

import (
	"errors"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestReadDirRejectsNamedPipe(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logs")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := ReadDirUnsorted(path)
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, syscall.ENOTDIR) {
			t.Fatalf("expected a directory error, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("opening a directory waited for a pipe writer")
	}
}
