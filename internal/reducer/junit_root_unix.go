//go:build unix

package reducer

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// openConfinedResultsRoot resolves buildPath/test-results component-by-component
// from projectDir without following symlinks, even through execute-only (0111)
// build directories, and returns an os.Root verified to match the same inode.
func openConfinedResultsRoot(projectDir, buildPath string) (*os.Root, error) {
	relBuild, err := filepath.Rel(projectDir, buildPath)
	if err != nil || relBuild == "." || relBuild == ".." || strings.HasPrefix(relBuild, ".."+string(filepath.Separator)) {
		return nil, nil
	}

	curFD, err := openUnixNoEINTR(projectDir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC)
	if err != nil {
		if isSkipDirProbeErr(err) {
			return nil, nil
		}
		return nil, err
	}
	defer func() {
		if curFD >= 0 {
			_ = unix.Close(curFD)
		}
	}()

	for part := range strings.SplitSeq(filepath.ToSlash(relBuild), "/") {
		if part == "" || part == "." {
			continue
		}
		nextFD, err := openatUnixNoEINTR(curFD, part, junitDirSearchFlag|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC)
		if err != nil {
			if isSkipDirProbeErr(err) {
				return nil, nil
			}
			return nil, err
		}
		_ = unix.Close(curFD)
		curFD = nextFD
	}

	trFD, err := openatUnixNoEINTR(curFD, "test-results", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC)
	if err != nil {
		if isSkipDirProbeErr(err) {
			return nil, nil
		}
		return nil, err
	}
	defer func() { _ = unix.Close(trFD) }()

	var wantStat unix.Stat_t
	for {
		err = unix.Fstat(trFD, &wantStat)
		if err != unix.EINTR {
			break
		}
	}
	if err != nil {
		return nil, err
	}

	resultsPath := filepath.Join(buildPath, "test-results")
	trRoot, err := os.OpenRoot(resultsPath)
	if err != nil {
		if isSkipDirProbeErr(err) {
			return nil, nil
		}
		return nil, err
	}
	gotInfo, err := trRoot.Stat(".")
	if err != nil {
		_ = trRoot.Close()
		return nil, err
	}
	gotStat, ok := gotInfo.Sys().(*syscall.Stat_t)
	if !ok || uint64(gotStat.Dev) != uint64(wantStat.Dev) || uint64(gotStat.Ino) != uint64(wantStat.Ino) {
		_ = trRoot.Close()
		return nil, nil
	}
	return trRoot, nil
}

func openUnixNoEINTR(path string, flags int) (int, error) {
	for {
		fd, err := unix.Open(path, flags, 0)
		if err != unix.EINTR {
			return fd, err
		}
	}
}

func openatUnixNoEINTR(dirfd int, path string, flags int) (int, error) {
	for {
		fd, err := unix.Openat(dirfd, path, flags, 0)
		if err != unix.EINTR {
			return fd, err
		}
	}
}

func isSkipDirProbeErr(err error) bool {
	return errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENOTDIR) || errors.Is(err, unix.ELOOP)
}
