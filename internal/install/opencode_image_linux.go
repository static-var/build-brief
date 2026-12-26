//go:build linux && !android

package install

import (
	"os"

	"golang.org/x/sys/unix"
)

const noExecMount = unix.ST_NOEXEC

func openRunningImage() (*os.File, error) {
	f, err := os.Open("/proc/self/exe")
	if err != nil {
		return nil, err
	}
	if _, err := pluginPathInfo(f, false); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
