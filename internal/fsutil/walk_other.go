//go:build !unix

package fsutil

import "os"

// WalkConfinedFiles visits accessible files below rel, skipping links.
// Paths passed to visit are slash-separated and relative to rel.
func WalkConfinedFiles(project *os.Root, rel string, visit func(string, os.FileInfo)) {
	walkRootedFiles(project, rel, "", visit)
}

// WalkFiles skips directory links, including a link at the walk root.
func WalkFiles(path string, visit func(string, os.FileInfo)) {
	walkPathFiles(path, "", visit)
}

// WalkOutputDirectory always has a readable root on these platforms.
func WalkOutputDirectory(root *os.Root, _ *os.File, visit func(string, os.FileInfo)) {
	WalkConfinedFiles(root, ".", visit)
}
