//go:build unix

package fsutil

import (
	"os"
	"path/filepath"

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

	// os.SameFile needs a native FileInfo. Accept it only for the inode
	// identified through the pinned directory.
	info, err := os.Lstat(filepath.Join(project.Name(), rel))
	if err != nil {
		return nil, err
	}
	if err := verifyIdentity(info, &st); err != nil {
		return nil, err
	}
	return info, nil
}
