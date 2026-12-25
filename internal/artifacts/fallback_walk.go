package artifacts

import (
	"errors"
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
	c.walkBuildDirs(func(build string, err error) {
		if err != nil {
			c.addError(build, err)
			return
		}
		if len(c.scope) != 0 {
			scanAvailableBuildDir(build, c.projectDir, c, hints)
			return
		}
		c.withRetryBuild(build, func() {
			// A stale listing must not suppress a second possible match.
			c.scanAvailableOutputs(build, hints, nil)
		})
	})
	for _, hint := range hints {
		addAvailableHintArtifact(hint, c.projectDir, c)
	}
}

// Only a complete, unambiguous retry can identify a remapped module.
// Linked builds already have their own pinned root.
func (c *artifactCollector) withRetryBuild(build string, scan func()) {
	closeLink, ok := c.bindBuildLink(build)
	if !ok {
		return
	}
	if closeLink != nil {
		defer closeLink()
		scan()
		return
	}
	root, rel, err := c.outputPath(build)
	if err != nil {
		c.addError(build, err)
		return
	}
	before, err := root.Lstat(rel)
	if err != nil {
		c.addError(build, err)
		return
	}
	if before.IsDir() {
		scan()
		after, err := root.Lstat(rel)
		if err == nil && os.SameFile(before, after) {
			return
		}
	}
	c.addError(build, errors.New("build directory changed during artifact discovery"))
}

func (c *artifactCollector) walkOutputRoot(path string, hints []string, visit func(string, fs.DirEntry) error) {
	if c.hintRoot == nil {
		walkArtifactRoot(path, c, hints, visit)
		return
	}
	dir, err := c.openOutputDirectory(path)
	if dir == nil {
		c.setCoverage(path, hints, false)
		c.addError(path, err)
		return
	}
	defer dir.close()
	walkArtifactEntries(path, c, hints, dir, visit)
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
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rel, info, err := c.statRootedOutput(root, rel)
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
