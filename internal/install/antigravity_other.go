//go:build !unix && !windows

package install

import "os"

func pluginDirectoryInfo(root *os.Root) (os.FileInfo, error) {
	return root.Stat(".")
}
