package install

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Check each existing ancestor before opening the next. A private child
// alone cannot prevent its parent from replacing the child by name.
func checkOpenCodePath(path string, executable bool) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return fmt.Errorf("expected a clean absolute path: %q", path)
	}
	if runtime.GOOS == "darwin" {
		// The system temporary directories are aliases under /private.
		if strings.HasPrefix(path, "/var/") || strings.HasPrefix(path, "/tmp/") {
			path = "/private" + path
		}
	}
	root := filepath.VolumeName(path) + string(filepath.Separator)
	current := root
	for part := range strings.SplitSeq(strings.TrimPrefix(path, root), string(filepath.Separator)) {
		if err := checkOpenCodeEntry(current, true, false); err != nil {
			return err
		}
		current = filepath.Join(current, part)
	}
	return checkOpenCodeEntry(current, false, executable)
}

func checkOpenCodeEntry(path string, ancestor, executable bool) error {
	entry, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if (executable && !entry.Mode().IsRegular()) || (!executable && !entry.IsDir()) {
		return fmt.Errorf("unexpected plugin path type: %s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	actual, err := pluginPathInfo(f, ancestor)
	if err != nil {
		return err
	}
	if !os.SameFile(entry, actual) {
		return fmt.Errorf("plugin path changed during installation: %s", path)
	}
	return nil
}
