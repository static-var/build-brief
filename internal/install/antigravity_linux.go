package install

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

func pluginDirectoryInfo(root *os.Root) (os.FileInfo, error) {
	info, err := unixPluginDirectoryInfo(root)
	if err != nil {
		return nil, err
	}
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	// NFSv4 allows grants that cannot be verified from Unix mode bits.
	size, err := unix.Fgetxattr(int(dir.Fd()), "system.nfs4_acl", nil)
	switch err {
	case unix.ENOTSUP, unix.ENODATA:
		return info, nil
	case nil:
		if size > 0 {
			return nil, fmt.Errorf("cannot verify the NFSv4 ACL on plugin directory %s", root.Name())
		}
		return info, nil
	default:
		return nil, fmt.Errorf("read plugin directory ACL for %s: %w", root.Name(), err)
	}
}
