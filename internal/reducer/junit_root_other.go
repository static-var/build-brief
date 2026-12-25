//go:build !unix

package reducer

import "os"

func openConfinedDirectory(project *os.Root, rel string) (*os.Root, error) {
	return project.OpenRoot(rel)
}
