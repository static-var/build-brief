//go:build (!darwin || ios) && (!linux || android)

package install

import "os"

func openRunningImage() (*os.File, error) {
	path, err := hookExecutable()
	if err != nil {
		return nil, err
	}
	return openCheckedOpenCodePath(path, true)
}
