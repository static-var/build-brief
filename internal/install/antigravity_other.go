//go:build (!darwin || ios) && (!linux || android) && !windows

package install

import (
	"fmt"
	"os"
	"runtime"
)

func pluginDirectoryInfo(*os.Root) (os.FileInfo, error) {
	return nil, fmt.Errorf("cannot verify Antigravity plugin directory permissions on %s", runtime.GOOS)
}
