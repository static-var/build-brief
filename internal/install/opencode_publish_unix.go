//go:build (linux && !android) || (darwin && !ios)

package install

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func writeOpenCodeHelper(dst, image *os.File) error {
	// Check the open file because the helper directory can be a separate mount.
	var fs unix.Statfs_t
	if err := unix.Fstatfs(int(dst.Fd()), &fs); err != nil {
		return fmt.Errorf("check OpenCode helper filesystem: %w", err)
	}
	if fs.Flags&noExecMount != 0 {
		return fmt.Errorf("cannot run the OpenCode helper in %s (noexec mount)", filepath.Dir(dst.Name()))
	}
	if _, err := io.Copy(dst, image); err != nil {
		return err
	}
	return dst.Chmod(0700)
}
