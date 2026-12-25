package fsutil

import (
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// OpenRelativeBuildTarget compares the named target with the build directory
// opened relative to its original parent. A changed parent cannot redirect it.
func OpenRelativeBuildTarget(project *os.Root, parent, target string) (*os.Root, error) {
	if filepath.IsAbs(target) {
		return nil, os.ErrPermission
	}
	dir, err := project.Open(parent)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	name, err := windows.NewNTUnicodeString("build")
	if err != nil {
		return nil, err
	}
	attrs := windows.OBJECT_ATTRIBUTES{
		RootDirectory: windows.Handle(dir.Fd()),
		ObjectName:    name,
		Attributes:    windows.OBJ_CASE_INSENSITIVE,
	}
	attrs.Length = uint32(unsafe.Sizeof(attrs))
	var h windows.Handle
	var status windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&h, windows.FILE_READ_ATTRIBUTES, &attrs, &status, nil, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		windows.FILE_OPEN, windows.FILE_DIRECTORY_FILE, 0, 0)
	if err != nil {
		if err == windows.STATUS_NOT_A_DIRECTORY {
			return nil, syscall.ENOTDIR
		}
		if code, ok := err.(windows.NTStatus); ok {
			return nil, code.Errno()
		}
		return nil, err
	}
	handle := os.NewFile(uintptr(h), "build")
	defer handle.Close()
	expected, err := handle.Stat()
	if err != nil {
		return nil, err
	}
	r, err := os.OpenRoot(dir.Name() + string(filepath.Separator) + target)
	if err != nil {
		return nil, err
	}
	actual, err := r.Stat(".")
	if err != nil || !os.SameFile(expected, actual) {
		r.Close()
		return nil, os.ErrPermission
	}
	return r, nil
}
