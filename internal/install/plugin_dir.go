package install

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Resolve one component at a time. Keep the parent handles to check for
// relocation without following a replacement path through an ancestor.
type pluginDir struct {
	root   *os.Root
	parent *pluginDir
	name   string
}

func openPluginDir(base, relative string) (*pluginDir, error) {
	if !filepath.IsLocal(relative) {
		return nil, os.ErrInvalid
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	dir := &pluginDir{root: root}
	for _, name := range strings.Split(filepath.Clean(relative), string(filepath.Separator)) {
		if name == "." {
			break
		}
		child, err := dir.child(name)
		if err != nil {
			dir.close()
			return nil, err
		}
		dir = child
	}
	return dir, nil
}

func (dir *pluginDir) close() {
	for ; dir != nil; dir = dir.parent {
		dir.root.Close()
	}
}

func (dir *pluginDir) child(name string) (*pluginDir, error) {
	if err := dir.check(); err != nil {
		return nil, err
	}
	if err := dir.root.Mkdir(name, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	info, err := dir.root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("expected a directory without links at %s", name)
	}
	target, err := dir.root.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	actual, err := target.Stat(".")
	if err != nil || !os.SameFile(info, actual) {
		target.Close()
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("plugin directory changed during installation: %s", name)
	}
	return &pluginDir{root: target, parent: dir, name: name}, nil
}

func (dir *pluginDir) check() error {
	info, err := pluginDirectoryInfo(dir.root)
	if err != nil {
		return err
	}
	if dir.parent == nil {
		return nil
	}
	if err := dir.parent.check(); err != nil {
		return err
	}
	current, err := dir.parent.root.Lstat(dir.name)
	if err != nil {
		return err
	}
	if !os.SameFile(info, current) {
		return fmt.Errorf("plugin directory changed during installation: %s", dir.name)
	}
	return nil
}

func (dir *pluginDir) writeJSON(name string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return dir.replace(name, append(data, '\n'))
}

// Replace the directory entry without opening or truncating an existing link target.
func (dir *pluginDir) replace(name string, data []byte) error {
	return dir.installFile(name, bytes.NewReader(data), false)
}

func (dir *pluginDir) installFile(name string, src io.Reader, executable bool) error {
	if err := dir.check(); err != nil {
		return err
	}
	tmp := ".build-brief-" + rand.Text()
	f, err := createPluginFile(dir.root, tmp)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, src)
	if err == nil && executable && runtime.GOOS != "windows" {
		err = f.Chmod(0o700)
	}
	if err != nil {
		f.Close()
		dir.root.Remove(tmp)
		return err
	}
	return dir.publish(f, tmp, name)
}

func (dir *pluginDir) publish(file *os.File, tmp, name string) error {
	defer dir.root.Remove(tmp)
	if err := file.Close(); err != nil {
		return err
	}
	if err := dir.check(); err != nil {
		return err
	}
	return dir.root.Rename(tmp, name)
}
