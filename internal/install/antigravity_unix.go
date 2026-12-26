//go:build (darwin && !ios) || (linux && !android)

package install

import (
	"fmt"
	"os"
	"syscall"
)

func pluginDirectoryInfo(root *os.Root) (os.FileInfo, error) {
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return pluginPathInfo(dir, false)
}

func pluginPathInfo(file *os.File, _ bool) (os.FileInfo, error) {
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || (stat.Uid != 0 && int(stat.Uid) != os.Geteuid()) {
		return nil, fmt.Errorf("plugin path must be owned by you or root: %s", file.Name())
	}
	if info.Mode().Perm()&0o022 != 0 {
		return nil, fmt.Errorf("plugin path is writable by group or others: %s", file.Name())
	}
	return checkPluginPermissions(file, info)
}
