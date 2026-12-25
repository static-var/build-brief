package artifacts

import (
	"io"
	"os"
	"strings"

	"build-brief/internal/fsutil"
)

// An incomplete listing cannot exclude any output. Probe each path instead.
type outputListing []string

func (names outputListing) has(name string) bool {
	if names == nil {
		return true
	}
	for _, child := range names {
		if strings.EqualFold(child, name) {
			return true
		}
	}
	return false
}

func (c *artifactCollector) listOutputs(build string) outputListing {
	if c.hintRoot == nil {
		return inspectOutputs(nil, build)
	}
	root, rel, err := c.outputPath(build)
	if err != nil {
		return nil
	}
	return inspectOutputs(root, rel)
}

func inspectOutputs(root *os.Root, build string) outputListing {
	const limit = 256
	dir, err := fsutil.OpenDirectory(root, build)
	if err != nil {
		return nil
	}
	names, err := dir.Readdirnames(limit)
	if closeErr := dir.Close(); closeErr != nil || err != nil && err != io.EOF || len(names) == limit {
		return nil
	}
	// A readable directory need not be searchable. In that case the
	// individual probes must still report permission errors.
	dot := build + string(os.PathSeparator) + "."
	if root == nil {
		_, err = os.Lstat(dot)
	} else {
		_, err = root.Lstat(dot)
	}
	if err != nil {
		return nil
	}
	return names
}
