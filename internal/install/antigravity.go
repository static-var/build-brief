package install

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"build-brief/internal/hook"
)

func installAntigravityPlugin(tool DetectedTool, rtkInstalled bool) error {
	home, err := userHomeDir()
	if err != nil {
		return err
	}
	relative, err := filepath.Rel(home, tool.PreferredTarget)
	if err != nil || !filepath.IsAbs(tool.PreferredTarget) || !filepath.IsLocal(relative) || relative == "." {
		return errors.New("expected a plugin directory under the user home")
	}
	binary, err := hookExecutable()
	if err != nil {
		return err
	}
	command, err := hookCommand(binary, hook.Antigravity)
	if err != nil {
		return err
	}

	anchor, err := os.OpenRoot(home)
	if err != nil {
		return err
	}
	defer anchor.Close()
	root := pluginDir{home: anchor}
	for _, name := range strings.Split(relative, string(filepath.Separator)) {
		root, err = root.child(name)
		if err != nil {
			return err
		}
	}
	rulesDir, err := root.child("rules")
	if err != nil {
		return err
	}
	rules := "---\ntrigger: always_on\n---\n\n" + globalInstructions(tool.Tool, rtkInstalled) + "\n"
	if err := rulesDir.replace("build-brief.md", []byte(rules)); err != nil {
		return err
	}

	hooks := map[string]any{
		"build-brief": map[string]any{
			"PreToolUse": []any{
				map[string]any{
					"matcher": "run_command",
					"hooks": []any{
						map[string]any{"type": "command", "command": command},
					},
				},
			},
		},
	}
	if err := root.writeJSON("hooks.json", hooks); err != nil {
		return err
	}
	return root.writeJSON("plugin.json", map[string]string{
		"$schema":     "https://antigravity.google/schemas/v1/plugin.json",
		"name":        "build-brief",
		"displayName": "build-brief",
		"version":     "1.0.0",
		"description": "Run Gradle with build-brief to keep build output short and retain the raw log.",
		"author":      "Static Var",
		"homepage":    "https://bb.staticvar.dev",
		"license":     "MIT",
	})
}

// Keep only the home handle between operations. A child handle follows a moved directory.
type pluginDir struct {
	home *os.Root
	path string
	info os.FileInfo
}

func (dir pluginDir) child(name string) (pluginDir, error) {
	if err := dir.check(); err != nil {
		return pluginDir{}, err
	}
	path := filepath.Join(dir.path, name)
	if err := dir.home.Mkdir(path, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
		return pluginDir{}, err
	}
	info, err := dir.home.Lstat(path)
	if err != nil {
		return pluginDir{}, err
	}
	if info.Mode().Type() != os.ModeDir {
		return pluginDir{}, fmt.Errorf("expected a directory without links at %s", path)
	}
	return pluginDir{home: dir.home, path: path, info: info}, nil
}

func (dir pluginDir) check() error {
	if dir.path == "" {
		return nil
	}
	current, err := dir.home.Lstat(dir.path)
	if err != nil {
		return err
	}
	if !os.SameFile(dir.info, current) {
		return fmt.Errorf("plugin directory changed during installation: %s", dir.path)
	}
	return nil
}

func (dir pluginDir) writeJSON(name string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return dir.replace(name, append(data, '\n'))
}

// Replace the directory entry without opening or truncating an existing link target.
func (dir pluginDir) replace(name string, data []byte) error {
	if err := dir.check(); err != nil {
		return err
	}
	tmp := filepath.Join(dir.path, ".build-brief-"+rand.Text())
	f, err := dir.home.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer dir.home.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return dir.publish(filepath.Base(tmp), name)
}

func (dir pluginDir) publish(tmp, name string) error {
	// Resolve the destination once so both names in Rename use the same directory.
	target, err := dir.home.OpenRoot(dir.path)
	if err != nil {
		return err
	}
	defer target.Close()
	info, err := target.Stat(".")
	if err != nil {
		return err
	}
	if !os.SameFile(dir.info, info) {
		return fmt.Errorf("plugin directory changed during installation: %s", dir.path)
	}
	if err := dir.check(); err != nil {
		return err
	}
	return target.Rename(tmp, name)
}
