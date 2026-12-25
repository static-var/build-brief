//go:build windows

package tracking

import (
	"errors"
	"fmt"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

func replaceTrackingFile(from, to string) error {
	// An open LoadReport handle can prevent Windows from replacing the file.
	deadline := time.Now().Add(time.Second)
	for delay := initialLockBackoff; ; delay = min(2*delay, lockPollInterval) {
		err := renameTrackingFile(from, to)
		if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return err
		}
		if time.Now().After(deadline) {
			return err
		}
		time.Sleep(delay)
	}
}

func ensureTrackingDir(dir string) error {
	info, err := os.Lstat(dir)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("tracking directory is a symlink: %s", dir)
		}
		if !info.IsDir() {
			return fmt.Errorf("tracking directory is not a directory: %s", dir)
		}
		return nil
	}
	if !os.IsNotExist(err) {
		return err
	}
	// Windows access is controlled by the user's profile ACLs; Go file modes are
	// mode-neutral there, so do not repair modes on existing path targets.
	return os.MkdirAll(dir, 0o700)
}
