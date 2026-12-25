//go:build unix && !darwin && !linux

package install

import "os"

func pluginDirectoryInfo(root *os.Root) (os.FileInfo, error) {
	return unixPluginDirectoryInfo(root)
}
