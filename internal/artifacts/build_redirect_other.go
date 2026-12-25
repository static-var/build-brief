//go:build !windows

package artifacts

import "os"

func isBuildRedirect(info os.FileInfo) bool {
	return info.Mode()&os.ModeSymlink != 0
}
