package install

import (
	"errors"
	"path/filepath"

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

	plugin, err := openPluginDir(home, relative)
	if err != nil {
		return err
	}
	defer plugin.close()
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
