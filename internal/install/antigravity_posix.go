//go:build unix && !darwin

package install

import "os"

func pluginDirectoryInfo(root *os.Root) (os.FileInfo, error) {
	return unixPluginDirectoryInfo(root)
}
