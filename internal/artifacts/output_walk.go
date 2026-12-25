package artifacts

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"build-brief/internal/fsutil"
)

// Open class and codegen directories relative to the selected
// checkout or its explicitly linked Gradle build directory.
func (c *artifactCollector) outputPath(path string) (*os.Root, string, error) {
	base, root := c.projectDir, c.hintRoot
	if link := c.linkedBuild; link != nil {
		base, root = link.dir, link.root
	}
	rel, err := filepath.Rel(base, path)
	if err != nil || !filepath.IsLocal(rel) {
		return nil, "", fs.ErrPermission
	}
	return root, rel, nil
}

func (c *artifactCollector) walkOutputFiles(path string, visit func(string, fs.FileInfo)) {
	// Only kotlin-classes has an intermediate output folder. A local
	// tmp link is valid, but the output directory itself must not be a link.
	if filepath.Base(path) == "kotlin-classes" {
		dir, err := c.openOutputDirectory(path)
		if err != nil || dir == nil {
			return
		}
		defer dir.close()
		fsutil.WalkConfinedFiles(dir.root, ".", visit)
		return
	}
	root, rel, err := c.outputPath(path)
	if err == nil {
		fsutil.WalkConfinedFiles(root, rel, visit)
	}
}

func (c *artifactCollector) openOutputDirectory(path string) (*directHint, error) {
	root, rel, err := c.artifactLocation(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if root == nil {
		return openSearchOutput(c.linkedBuild.search, rel)
	}
	rel, info, err := c.statRootedOutput(root, rel)
	if os.IsNotExist(err) || err == nil && !info.IsDir() {
		return nil, nil
	}
	var dir *os.Root
	if os.IsPermission(err) {
		// Resolve intermediate links before the no-follow search. The
		// output directory itself must still be a real directory.
		if c.linkedBuild == nil {
			_, parent, resolveErr := c.resolveOutputDir(filepath.Dir(rel))
			if os.IsNotExist(resolveErr) || errors.Is(resolveErr, syscall.ENOTDIR) {
				return nil, nil
			}
			if os.IsPermission(resolveErr) && filepath.Base(filepath.Dir(rel)) == "outputs" {
				// Without a search handle, opening a verified child can
				// still distinguish an absent directory from an alias.
				build := filepath.Dir(filepath.Dir(rel))
				expected, err := root.Lstat(build)
				if err != nil {
					return nil, err
				}
				search, err := fsutil.OpenSearchDirectory(root, build, expected)
				if err != nil {
					return nil, err
				}
				defer search.Close()
				return openSearchOutput(search, filepath.Join("outputs", filepath.Base(rel)))
			}
			if resolveErr != nil {
				return nil, resolveErr
			}
			rel = filepath.Join(parent, filepath.Base(rel))
		}
		dir, err = fsutil.OpenConfinedDirectory(root, rel)
		if err != nil || dir == nil {
			return nil, err
		}
		info, err = dir.Stat(".")
		if err != nil {
			dir.Close()
			return nil, err
		}
	} else if err == nil {
		dir, err = openBundleDirectory(root, rel, info)
	}
	if err != nil {
		return nil, err
	}
	return &directHint{root: dir, info: info}, nil
}

func openSearchOutput(search *fsutil.SearchDirectory, rel string) (*directHint, error) {
	// Search access may not permit an os.Root for the build. Keep
	// the opened output handle even when /dev/fd is unavailable.
	file, err := search.OpenDir(rel)
	if file == nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	return &directHint{file: file, info: info}, nil
}
