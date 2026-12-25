//go:build darwin && !ios

package install

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"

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

	// One attrreference_t followed by kauth_filesec from Darwin's sys/kauth.h.
	attrs := unix.Attrlist{Bitmapcount: unix.ATTR_BIT_MAP_COUNT, Commonattr: unix.ATTR_CMN_EXTENDED_SECURITY}
	var result struct {
		Size, Offset, Length uint32
		Magic                uint32
		Owner, Group         [16]byte
		Count, Flags         uint32
		Entries              [128]struct {
			Principal     [16]byte
			Flags, Rights uint32
		}
	}
	_, _, errno := syscall.Syscall6(unix.SYS_FGETATTRLIST, dir.Fd(), uintptr(unsafe.Pointer(&attrs)), uintptr(unsafe.Pointer(&result)), unsafe.Sizeof(result), 0, 0)
	if errno != 0 {
		return nil, fmt.Errorf("read plugin directory ACL for %s: %w", root.Name(), errno)
	}
	if result.Length == 0 {
		return info, nil
	}
	const fileSecMagic = 0x012cc16d
	if result.Offset != 8 || result.Magic != fileSecMagic || result.Length < 44 || result.Size != 12+result.Length {
		return nil, fmt.Errorf("invalid plugin directory ACL for %s", root.Name())
	}
	if result.Count == ^uint32(0) { // KAUTH_FILESEC_NOACL
		return info, nil
	}
	if result.Count > uint32(len(result.Entries)) || result.Length != 44+24*result.Count {
		return nil, fmt.Errorf("incomplete plugin directory ACL for %s", root.Name())
	}

	// Reject explicit and inheritable grants, including deletion and changes to permissions.
	const permit, kindMask = 1, 0xf
	const genericWrite, genericAll = 1 << 23, 1 << 21
	const writeRights = 0x3574 // KAUTH_VNODE_WRITE_RIGHTS for directory ACLs
	for _, entry := range result.Entries[:result.Count] {
		if entry.Flags&kindMask == permit && entry.Rights&(writeRights|genericWrite|genericAll) != 0 {
			return nil, fmt.Errorf("plugin directory ACL grants write access: %s", root.Name())
		}
	}
	return info, nil
}
