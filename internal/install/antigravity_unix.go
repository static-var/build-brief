//go:build (darwin && !ios) || (linux && !android)

package install

import (
	"fmt"
	"os"
	"syscall"
)

func unixPluginDirectoryInfo(root *os.Root) (os.FileInfo, error) {
	info, err := root.Stat(".")
	if err != nil {
		return nil, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || (stat.Uid != 0 && int(stat.Uid) != os.Geteuid()) || info.Mode().Perm()&0o022 != 0 {
		return nil, fmt.Errorf("plugin directory must be owned by you or root and not writable by group or others: %s", root.Name())
	}
	return info, nil
}
