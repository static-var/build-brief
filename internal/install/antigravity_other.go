//go:build (!darwin || ios) && (!linux || android) && !windows

package install

import (
	"fmt"
	"os"
	"runtime"
)

func pluginDirectoryInfo(*os.Root) (os.FileInfo, error) {
	return nil, fmt.Errorf("cannot verify plugin directory permissions on %s", runtime.GOOS)
}

func pluginPathInfo(*os.File, bool) (os.FileInfo, error) {
	return nil, fmt.Errorf("cannot verify plugin permissions on %s", runtime.GOOS)
}
