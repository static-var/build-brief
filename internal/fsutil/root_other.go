//go:build !unix

package fsutil

import "os"

func OpenConfinedDirectory(project *os.Root, rel string) (*os.Root, error) {
	return project.OpenRoot(rel)
}
