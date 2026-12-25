//go:build !unix

package install

import "os"

// Windows uses profile ACLs. File mode bits do not describe directory permissions.
func pluginDirectoryInfo(root *os.Root) (os.FileInfo, error) {
	return root.Stat(".")
}
