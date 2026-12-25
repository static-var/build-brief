package install

import (
	"errors"
	"os"
	"path/filepath"

	"build-brief/internal/hook"
)

func installAntigravityPlugin(tool DetectedTool, rtkInstalled bool) error {
	root := tool.PreferredTarget
	if !filepath.IsAbs(root) {
		return errors.New("expected an absolute plugin directory")
	}
	binary, err := hookExecutable()
	if err != nil {
		return err
	}
	command, err := hookCommand(binary, hook.Antigravity)
	if err != nil {
		return err
	}

	rulesDir := filepath.Join(root, "rules")
	if err := os.MkdirAll(rulesDir, 0o755); err != nil {
		return err
	}
	rules := "---\ntrigger: always_on\n---\n\n" + globalInstructions(tool.Tool, rtkInstalled) + "\n"
	if err := os.WriteFile(filepath.Join(rulesDir, "build-brief.md"), []byte(rules), 0o644); err != nil {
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
	if err := writeJSONFile(filepath.Join(root, "hooks.json"), hooks); err != nil {
		return err
	}
	return writeJSONFile(filepath.Join(root, "plugin.json"), map[string]string{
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
