//go:build unix

package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// StatConfinedFile reads metadata without opening the hinted file.
func StatConfinedFile(project *os.Root, rel string) (os.FileInfo, error) {
	info, err := lstatSearchable(project, rel)
	if info != nil && !info.Mode().IsRegular() {
		return nil, os.ErrPermission
	}
	return info, err
}

// LstatConfined retries a lookup under a search-only directory without following links.
func LstatConfined(project *os.Root, rel string) (os.FileInfo, error) {
	info, err := project.Lstat(rel)
	if !errors.Is(err, os.ErrPermission) {
		return info, err
	}
	if child, retryErr := lstatSearchable(project, rel); child != nil || retryErr != nil {
		return child, retryErr
	}
	return nil, err
}

func lstatSearchable(project *os.Root, rel string) (os.FileInfo, error) {
	if !filepath.IsLocal(rel) || rel != filepath.Clean(rel) {
		return nil, os.ErrPermission
	}
	dir, err := openConfinedDir(project, filepath.Dir(rel), dirSearchFlag)
	if dir == nil {
		return nil, err
	}
	defer dir.Close()
	return lstatAt(dir, filepath.Base(rel))
}

func lstatAt(dir *os.File, name string) (os.FileInfo, error) {
	var st unix.Stat_t
	var err error
	for {
		err = unix.Fstatat(int(dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW)
		if err != unix.EINTR {
			break
		}
	}
	if err != nil {
		return nil, err
	}
	return &confinedFileInfo{name: name, stat: st}, nil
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
func (f *confinedFileInfo) IsDir() bool { return f.stat.Mode&unix.S_IFMT == unix.S_IFDIR }
func (f *confinedFileInfo) Sys() any {
	copy := f.stat
	return &copy
}

func (f *confinedFileInfo) Mode() os.FileMode {
	mode := os.FileMode(f.stat.Mode & 0777)
	switch f.stat.Mode & unix.S_IFMT {
	case unix.S_IFREG:
	case unix.S_IFDIR:
		mode |= os.ModeDir
	case unix.S_IFLNK:
		mode |= os.ModeSymlink
	case unix.S_IFIFO:
		mode |= os.ModeNamedPipe
	case unix.S_IFSOCK:
		mode |= os.ModeSocket
	case unix.S_IFCHR:
		mode |= os.ModeDevice | os.ModeCharDevice
	case unix.S_IFBLK:
		mode |= os.ModeDevice
	default:
		mode |= os.ModeIrregular
	}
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
