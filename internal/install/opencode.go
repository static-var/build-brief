package install

import (
	_ "embed"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
)

//go:embed opencode.ts
var openCodeTemplate string

func openCodePluginSource(binary string) string {
	quoted, _ := json.Marshal(binary)
	return strings.Replace(openCodeTemplate, `"__BUILD_BRIEF__"`, string(quoted), 1)
}

func installOpenCodePlugin(tool DetectedTool) (string, error) {
	if len(tool.Tool.GlobalTargets) == 0 || !filepath.IsAbs(tool.Tool.GlobalTargets[0]) {
		return "", errors.New("missing OpenCode config directory")
	}
	// A separate legacy AGENTS.md must not redirect the active plugin.
	base := filepath.Dir(tool.Tool.GlobalTargets[0])
	binary, err := hookExecutable()
	if err != nil {
		return "", err
	}
	target := filepath.Join(base, "plugins", "build-brief.ts")
	if err := replaceConfigFile(target, []byte(openCodePluginSource(binary))); err != nil {
		return "", err
	}
	return target, nil
}
