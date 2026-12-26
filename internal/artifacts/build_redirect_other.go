//go:build !windows

package artifacts

import "os"

func openBuildVolume(path string, _ bool) (*os.Root, error) {
	return os.OpenRoot(path)
}

func isBuildRedirect(info os.FileInfo) bool {
	return info.Mode()&os.ModeSymlink != 0
}
