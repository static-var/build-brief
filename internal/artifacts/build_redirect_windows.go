package artifacts

import (
	"os"
	"syscall"
)

func isBuildRedirect(info os.FileInfo) bool {
	if info.Mode()&os.ModeSymlink != 0 {
		return true
	}
	// Junctions are irregular directories. Readlink checks the reparse tag.
	const mask = syscall.FILE_ATTRIBUTE_DIRECTORY | syscall.FILE_ATTRIBUTE_REPARSE_POINT
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return ok && info.Mode().Type() == os.ModeIrregular && data.FileAttributes&mask == mask
}
