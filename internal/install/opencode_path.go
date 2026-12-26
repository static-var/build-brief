package install

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"
)

// Check each existing ancestor before opening the next. A private child
// alone cannot prevent its parent from replacing the child by name.
func openCheckedOpenCodePath(path string, executable bool) (*os.File, error) {
	if !utf8.ValidString(path) || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, fmt.Errorf("expected a clean absolute path: %q", path)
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
		dir, err := openCheckedOpenCodeEntry(current, true, false)
		if err != nil {
			return nil, err
		}
		dir.Close()
		current = filepath.Join(current, part)
	}
	return openCheckedOpenCodeEntry(current, false, executable)
}

func openCheckedOpenCodeEntry(path string, ancestor, executable bool) (*os.File, error) {
	entry, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if (executable && !entry.Mode().IsRegular()) || (!executable && !entry.IsDir()) {
		return nil, fmt.Errorf("unexpected plugin path type: %s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	actual, err := pluginPathInfo(f, ancestor)
	if err != nil {
		f.Close()
		return nil, err
	}
	if !os.SameFile(entry, actual) {
		f.Close()
		return nil, fmt.Errorf("plugin path changed during installation: %s", path)
	}
	return f, nil
}
