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

	root, err := os.OpenRoot(home)
	if err != nil {
		return err
	}
	for _, name := range strings.Split(relative, string(filepath.Separator)) {
		child, err := openPluginDir(root, name)
		root.Close()
		if err != nil {
			return err
		}
		root = child
	}
	defer root.Close()
	rulesDir, err := openPluginDir(root, "rules")
	if err != nil {
		return err
	}
	defer rulesDir.Close()
	rules := "---\ntrigger: always_on\n---\n\n" + globalInstructions(tool.Tool, rtkInstalled) + "\n"
	if err := replacePluginFile(rulesDir, "build-brief.md", []byte(rules)); err != nil {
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
	if err := writePluginJSON(root, "hooks.json", hooks); err != nil {
		return err
	}
	return writePluginJSON(root, "plugin.json", map[string]string{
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

func openPluginDir(parent *os.Root, name string) (*os.Root, error) {
	if err := parent.Mkdir(name, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	info, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if info.Mode().Type() != os.ModeDir {
		return nil, fmt.Errorf("expected a directory without links at %s", filepath.Join(parent.Name(), name))
	}
	dir, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	// Root permits relative symlinks. Check that we opened the directory inspected above.
	actual, err := dir.Stat(".")
	if err != nil {
		dir.Close()
		return nil, err
	}
	if !os.SameFile(info, actual) {
		dir.Close()
		return nil, fmt.Errorf("plugin directory changed during installation: %s", filepath.Join(parent.Name(), name))
	}
	return dir, nil
}

func writePluginJSON(dir *os.Root, name string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return replacePluginFile(dir, name, append(data, '\n'))
}

// Replace the directory entry without opening or truncating an existing link target.
func replacePluginFile(dir *os.Root, name string, data []byte) error {
	tmp := ".build-brief-" + rand.Text()
	f, err := dir.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer dir.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return dir.Rename(tmp, name)
}
