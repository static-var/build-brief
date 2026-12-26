//go:build linux && !android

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
	var fs unix.Statfs_t
	if err := unix.Fstatfs(int(dir.Fd()), &fs); err != nil {
		return nil, fmt.Errorf("check plugin filesystem for %s: %w", root.Name(), err)
	}
	if isSMBFilesystem(uint32(fs.Type)) {
		return nil, fmt.Errorf("cannot verify server permissions for plugin directory %s on SMB", root.Name())
	}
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

func isSMBFilesystem(kind uint32) bool {
	return kind == unix.CIFS_SUPER_MAGIC || kind == unix.SMB_SUPER_MAGIC || kind == unix.SMB2_SUPER_MAGIC
}
