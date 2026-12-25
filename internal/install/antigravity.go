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
	plugin := &pluginDir{root: anchor}
	for _, name := range strings.Split(relative, string(filepath.Separator)) {
		plugin, err = plugin.child(name)
		if err != nil {
			return err
		}
		defer plugin.root.Close()
	}
	rulesDir, err := plugin.child("rules")
	if err != nil {
		return err
	}
	defer rulesDir.root.Close()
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
	if err := plugin.writeJSON("hooks.json", hooks); err != nil {
		return err
	}
	return plugin.writeJSON("plugin.json", map[string]string{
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

// Resolve one component at a time. Keep the parent handles to check for
// relocation without following a replacement path through an ancestor.
type pluginDir struct {
	root   *os.Root
	parent *pluginDir
	name   string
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
	if err := dir.check(); err != nil {
		return err
	}
	tmp := ".build-brief-" + rand.Text()
	f, err := dir.root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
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
