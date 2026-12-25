package artifacts

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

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
		// Use one handle for all output roots, even if the build name is
		// replaced and restored between the two identity checks.
		link := &linkedBuildRoot{dir: build, projectPath: rel}
		link.root, err = openBundleDirectory(root, rel, before)
		if errors.Is(err, syscall.EACCES) {
			link.search, err = fsutil.OpenSearchDirectory(root, rel, before)
		}
		if err != nil {
			c.addError(build, err)
			return
		}
		if link.search != nil {
			defer link.search.Close()
		} else {
			defer link.root.Close()
		}
		c.linkedBuild = link
		defer func() { c.linkedBuild = nil }()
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
	var dir *directHint
	var err error
	if link := c.linkedBuild; link != nil && link.search != nil {
		dir, err = link.openSearchOutput(path)
		if dir != nil {
			// Bundle metadata must use the same verified output as the walk.
			c.linkedBuild = &linkedBuildRoot{dir: path, root: dir.root}
			defer func() { c.linkedBuild = link }()
		}
	} else {
		dir, err = c.openOutputDirectory(path)
	}
	if dir == nil {
		c.setCoverage(path, hints, false)
		c.addError(path, err)
		return
	}
	defer dir.close()
	walkArtifactEntries(path, c, hints, dir, visit)
}

func (link *linkedBuildRoot) openSearchOutput(path string) (*directHint, error) {
	rel, err := filepath.Rel(link.dir, path)
	if err != nil {
		return nil, err
	}
	root, err := link.search.OpenRoot(rel)
	if root == nil {
		return nil, err
	}
	info, err := root.Stat(".")
	if err != nil {
		root.Close()
		return nil, err
	}
	return &directHint{root: root, info: info}, nil
}
