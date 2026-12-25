//go:build unix

package fsutil

import (
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// StatConfinedFile reads metadata without opening the hinted file.
func StatConfinedFile(project *os.Root, rel string) (os.FileInfo, error) {
	if !filepath.IsLocal(rel) || rel != filepath.Clean(rel) {
		return nil, os.ErrPermission
	}
	dir, err := openConfinedDir(project, filepath.Dir(rel), dirSearchFlag)
	if dir == nil {
		return nil, err
	}
	defer dir.Close()
	var st unix.Stat_t
	for {
		err = unix.Fstatat(int(dir.Fd()), filepath.Base(rel), &st, unix.AT_SYMLINK_NOFOLLOW)
		if err != unix.EINTR {
			break
		}
	}
	if err != nil {
		return nil, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return nil, os.ErrPermission
	}

	return &confinedFileInfo{name: filepath.Base(rel), stat: st}, nil
}

type confinedFileInfo struct {
	name string
	stat unix.Stat_t
}

func (f *confinedFileInfo) Name() string { return f.name }
func (f *confinedFileInfo) Size() int64  { return int64(f.stat.Size) }
func (f *confinedFileInfo) ModTime() time.Time {
	return time.Unix(int64(f.stat.Mtim.Sec), int64(f.stat.Mtim.Nsec))
}
func (f *confinedFileInfo) IsDir() bool { return false }
func (f *confinedFileInfo) Sys() any {
	copy := f.stat
	return &copy
}

func (f *confinedFileInfo) Mode() os.FileMode {
	mode := os.FileMode(f.stat.Mode & 0777)
	if f.stat.Mode&unix.S_ISUID != 0 {
		mode |= os.ModeSetuid
	}
	if f.stat.Mode&unix.S_ISGID != 0 {
		mode |= os.ModeSetgid
	}
	if f.stat.Mode&unix.S_ISVTX != 0 {
		mode |= os.ModeSticky
	}
	return mode
}

// SameFile compares native and descriptor-relative hint metadata.
func SameFile(a, b os.FileInfo) bool {
	if a == nil || b == nil {
		return false
	}
	left, leftConfined := a.(*confinedFileInfo)
	right, rightConfined := b.(*confinedFileInfo)
	switch {
	case leftConfined && rightConfined:
		return left.stat.Dev == right.stat.Dev && left.stat.Ino == right.stat.Ino
	case leftConfined:
		return verifyIdentity(b, &left.stat) == nil
	case rightConfined:
		return verifyIdentity(a, &right.stat) == nil
	default:
		return os.SameFile(a, b)
	}
}
