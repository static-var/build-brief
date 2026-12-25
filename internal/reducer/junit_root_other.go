//go:build !unix

package reducer

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func openConfinedResultsRoot(projectDir, buildPath string) (*os.Root, error) {
	relBuild, err := filepath.Rel(projectDir, buildPath)
	if err != nil || relBuild == "." || relBuild == ".." || strings.HasPrefix(relBuild, ".."+string(filepath.Separator)) {
		return nil, nil
	}
	projectRoot, err := os.OpenRoot(projectDir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = projectRoot.Close() }()

	buildInfo, err := projectRoot.Lstat(relBuild)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if buildInfo.Mode()&fs.ModeSymlink != 0 || !buildInfo.IsDir() {
		return nil, nil
	}

	relResults := filepath.Join(relBuild, "test-results")
	trInfo, err := projectRoot.Lstat(relResults)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if trInfo.Mode()&fs.ModeSymlink != 0 || !trInfo.IsDir() {
		return nil, nil
	}

	trRoot, err := projectRoot.OpenRoot(relResults)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	return trRoot, nil
}
