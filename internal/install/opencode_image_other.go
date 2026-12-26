//go:build (!darwin || ios) && (!linux || android)

package install

import (
	"io"
	"os"
)

func writeOpenCodeHelper(dst, image *os.File) error {
	// On Windows, createPluginFile grants the current user execute access.
	_, err := io.Copy(dst, image)
	return err
}

func openRunningImage() (*os.File, error) {
	path, err := hookExecutable()
	if err != nil {
		return nil, err
	}
	return openCheckedOpenCodePath(path, true)
}
