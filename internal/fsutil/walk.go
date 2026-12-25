package fsutil

import (
	"io/fs"
	"os"
)

func walkRootedFiles(project *os.Root, rel, prefix string, visit func(string, os.FileInfo)) {
	dir, _ := OpenConfinedDirectory(project, rel)
	if dir == nil {
		return
	}
	defer dir.Close()
	_ = fs.WalkDir(dir.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && d.Type()&fs.ModeSymlink == 0 {
			if info, err := d.Info(); err == nil {
				visit(prefix+path, info)
			}
		}
		return nil
	})
}
