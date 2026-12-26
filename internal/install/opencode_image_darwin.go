//go:build darwin && !ios

package install

import (
	"errors"
	"os"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

const noExecMount = unix.MNT_NOEXEC

func openRunningImage() (*os.File, error) {
	path, err := hookExecutable()
	if err != nil {
		return nil, err
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	if err := verifyRunningImage(f); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func verifyRunningImage(f *os.File) error {
	info, err := pluginPathInfo(f, false)
	if err != nil {
		return err
	}
	// Darwin's proc_regionwithpathinfo starts with proc_regioninfo and the
	// vnode stat. Query the region containing this code, not the launch name.
	var region struct {
		_             [80]byte
		Address, Size uint64
		Device        uint32
		_             [4]byte
		Inode         uint64
		_             [1160]byte
	}
	const procInfoCallPIDInfo, procPIDRegionPathInfo = 2, 8
	pc, _, _, ok := runtime.Caller(0)
	if !ok {
		return errors.New("cannot locate running code")
	}
	n, _, errno := syscall.Syscall6(unix.SYS_PROC_INFO, procInfoCallPIDInfo, uintptr(os.Getpid()), procPIDRegionPathInfo, pc, uintptr(unsafe.Pointer(&region)), unsafe.Sizeof(region))
	if errno != 0 {
		return errno
	}
	stat := info.Sys().(*syscall.Stat_t)
	if n != unsafe.Sizeof(region) || uint64(pc)-region.Address >= region.Size || !info.Mode().IsRegular() || uint32(stat.Dev) != region.Device || stat.Ino != region.Inode {
		return errors.New("executable does not match the running image")
	}
	return nil
}
