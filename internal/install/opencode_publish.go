package install

import (
	"crypto/rand"
	"encoding/json"
	"io"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// Publish a new adapter only after its private executable is ready. A retry
// never has to claim a file left behind by an interrupted first install.
func publishOpenCodePlugin(config, plugins *pluginDir, base, name string, old []byte) error {
	image, err := openRunningImage()
	if err != nil {
		return err
	}
	defer image.Close()

	const folder = ".build-brief"
	bin, err := config.child(folder)
	if err != nil {
		return err
	}
	defer bin.root.Close()
	if err := bin.check(); err != nil {
		return err
	}
	fresh := "build-brief-" + rand.Text()
	if runtime.GOOS == "windows" {
		fresh += ".exe"
	}
	f, err := createPluginFile(bin.root, fresh)
	if err != nil {
		return err
	}
	keep := false
	defer func() {
		if !keep {
			bin.root.Remove(fresh)
		}
	}()
	_, err = io.Copy(f, image)
	if err == nil && runtime.GOOS != "windows" {
		err = f.Chmod(0700)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := bin.check(); err != nil {
		return err
	}

	dir := filepath.Join(base, folder)
	if previous := activeOpenCodeHelper(old, dir); previous != "" {
		// An existing managed adapter can switch versions with just one rename.
		return bin.root.Rename(fresh, previous)
	}
	if err := plugins.replace(name, []byte(openCodePluginSource(filepath.Join(dir, fresh)))); err != nil {
		return err
	}
	keep = true
	return nil
}

var openCodeHelperName = regexp.MustCompile(`^build-brief-[A-Z2-7]{26,}(\.exe)?$`)

func activeOpenCodeHelper(old []byte, dir string) string {
	source := strings.ReplaceAll(string(old), "\r\n", "\n")
	_, tail, _ := strings.Cut(source, "\nconst binary = ")
	literal, _, _ := strings.Cut(tail, "\n")
	var path string
	if json.Unmarshal([]byte(literal), &path) != nil || source != openCodePluginSource(path) {
		return ""
	}
	name := filepath.Base(path)
	if !openCodeHelperName.MatchString(name) || (runtime.GOOS == "windows") != strings.HasSuffix(name, ".exe") || path != filepath.Join(dir, name) {
		return ""
	}
	return name
}
