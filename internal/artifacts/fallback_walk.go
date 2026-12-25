package artifacts

import (
	"io/fs"
	"os"
	"path/filepath"

	"build-brief/internal/fsutil"
)

// A unique match requires a complete listing of the original checkout.
// Verifying only the files found through the current pathname can miss siblings.
func (c *artifactCollector) collectFallback(hints []string) {
	hints, truncated := resolveScanHints(c.projectDir, hints)
	c.metadata.HintsTruncated = truncated
	c.metadata.Truncated = truncated
	_ = fs.WalkDir(c.hintRoot.FS(), ".", func(rel string, entry fs.DirEntry, err error) error {
		if err != nil {
			c.addError(filepath.Join(c.projectDir, filepath.FromSlash(rel)), err)
			return nil
		}
		if rel == "." {
			entry = hintEntry{entry, filepath.Base(c.projectDir)}
		}
		if entry.Name() == "build" && (entry.IsDir() || entry.Type()&fs.ModeSymlink != 0) {
			build := filepath.Join(c.projectDir, filepath.FromSlash(rel))
			if closeLink := c.bindBuildLink(build); closeLink != nil {
				defer closeLink()
			} else if !entry.IsDir() {
				return nil
			}
			for _, root := range artifactRoots {
				path := filepath.Join(append([]string{build}, root.parts...)...)
				c.scanFallbackRoot(path, hints)
			}
			if entry.IsDir() {
				return fs.SkipDir
			}
		}
		if entry.IsDir() && ShouldSkipDir(entry) {
			return fs.SkipDir
		}
		return nil
	})
	for _, hint := range hints {
		addAvailableHintArtifact(hint, c.projectDir, c)
	}
}

func (c *artifactCollector) scanFallbackRoot(path string, hints []string) {
	dir, err := c.openOutputDirectory(path)
	if err != nil {
		c.addError(path, err)
		return
	}
	if dir == nil {
		return
	}
	defer dir.close()
	walkArtifactEntries(path, c, hints, dir.walkDir, c.visitAvailable)
}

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
	if err != nil {
		return nil, err
	}
	rel, info, err := statRootedOutput(root, rel)
	if os.IsNotExist(err) || err == nil && !info.IsDir() {
		return nil, nil
	}
	var dir *os.Root
	if os.IsPermission(err) {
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
