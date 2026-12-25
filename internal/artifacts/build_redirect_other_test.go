//go:build !windows

package artifacts

import "testing"

func localAliasTempDir(t *testing.T) string {
	t.Helper()
	return t.TempDir()
}
