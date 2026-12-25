package artifacts

import (
	"io/fs"
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

func openBuildVolume(path string, checkAlias bool) (*os.Root, error) {
	if !checkAlias {
		return os.OpenRoot(path)
	}
	volume := localAliasVolume(path, driveDevice)
	if volume == "" {
		return nil, fs.ErrPermission
	}
	return os.OpenRoot(volume)
}

// Check the drive mapping without touching the filesystem. Open the local
// device directly so that a later drive remapping cannot change the target.
func localAliasVolume(path string, lookup func(string) string) string {
	if len(path) != 3 || path[1:] != `:\` {
		return ""
	}
	letter := path[0]
	if !('A' <= letter && letter <= 'Z' || 'a' <= letter && letter <= 'z') {
		return ""
	}
	device := lookup(path[:2])
	number, ok := strings.CutPrefix(device, `\Device\HarddiskVolume`)
	if !ok || number == "" || strings.Trim(number, "0123456789") != "" {
		return ""
	}
	return `\\?\GLOBALROOT` + device + `\`
}

func driveDevice(drive string) string {
	name, err := windows.UTF16PtrFromString(drive)
	if err != nil {
		return ""
	}
	var buf [1024]uint16
	n, err := windows.QueryDosDevice(name, &buf[0], uint32(len(buf)))
	if err != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

func isBuildRedirect(info os.FileInfo) bool {
	if info.Mode()&os.ModeSymlink != 0 {
		return true
	}
	// Junctions are irregular directories. Readlink checks the reparse tag.
	const mask = syscall.FILE_ATTRIBUTE_DIRECTORY | syscall.FILE_ATTRIBUTE_REPARSE_POINT
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return ok && info.Mode().Type() == os.ModeIrregular && data.FileAttributes&mask == mask
}
