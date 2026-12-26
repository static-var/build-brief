package install

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

//go:embed opencode.ts
var openCodeTemplate string

func openCodePluginSource(binary string) string {
	quoted, _ := json.Marshal(binary)
	return strings.Replace(openCodeTemplate, `"__BUILD_BRIEF__"`, string(quoted), 1)
}

func openCodeConfig(home, base string) (*pluginDir, error) {
	if !filepath.IsAbs(base) {
		return nil, errors.New("expected an absolute OpenCode config directory")
	}
	if rel, err := filepath.Rel(home, base); err == nil && filepath.IsLocal(rel) {
		return openPluginDir(home, rel)
	}
	// A custom config outside the home must also have a trusted path.
	volume := filepath.VolumeName(base) + string(filepath.Separator)
	return openPluginDir(volume, strings.TrimPrefix(base, volume))
}

func installOpenCodePlugin(tool DetectedTool, rtkInstalled bool) ([]string, error) {
	if len(tool.Tool.GlobalTargets) == 0 {
		return nil, errors.New("missing OpenCode config directory")
	}
	home, err := userHomeDir()
	if err != nil {
		return nil, err
	}
	base := filepath.Dir(tool.Tool.GlobalTargets[0])
	config, err := openCodeConfig(home, base)
	if err != nil {
		return nil, err
	}
	defer config.close()
	plugins, err := config.child("plugins")
	if err != nil {
		return nil, err
	}
	defer plugins.root.Close()
	const name = "build-brief.ts"
	target := filepath.Join(base, "plugins", name)
	binary := "build-brief"
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	source := []byte(openCodePluginSource(filepath.Join(base, ".build-brief", binary)))
	old, err := readOpenCodeFile(plugins, name)
	if err != nil {
		return nil, err
	}
	if old != nil && !generatedOpenCodePlugin(old) {
		return nil, fmt.Errorf("refusing to overwrite a custom plugin at %s", target)
	}

	if err := installOpenCodeBinary(config, binary, bytes.Equal(old, source)); err != nil {
		return nil, err
	}
	if err := plugins.replace(name, source); err != nil {
		return nil, err
	}
	installed := []string{fmt.Sprintf("%s plugin -> %s", tool.Tool.Name, target)}
	// Only the default profile has a legacy location.
	for _, previous := range tool.Tool.GlobalTargets[1:] {
		legacy := filepath.Dir(previous)
		if legacy != base && fileExists(filepath.Join(legacy, "plugins", name)) {
			if err := removeLegacyOpenCodePlugin(home, legacy, name); err != nil {
				return installed, err
			}
		}
	}

	if target := tool.PreferredTarget; target != "" && fileExists(target) {
		dir := config
		if filepath.Dir(target) != base {
			dir, err = openCodeConfig(home, filepath.Dir(target))
			if err != nil {
				return installed, err
			}
			defer dir.close()
		}
		existing, err := readOpenCodeFile(dir, "AGENTS.md")
		if err != nil || existing == nil {
			return installed, err
		}
		content := instructionBlockContent(string(existing), globalInstructions(tool.Tool, rtkInstalled))
		if err := dir.replace("AGENTS.md", content); err != nil {
			return installed, err
		}
		installed = append(installed, fmt.Sprintf("%s -> %s", tool.Tool.Name, target))
	}
	return installed, nil
}

func installOpenCodeBinary(config *pluginDir, binary string, refresh bool) error {
	// Keep the installed hook independent of moves and replacements of the original binary.
	bin, err := config.child(".build-brief")
	if err != nil {
		return err
	}
	defer bin.root.Close()
	if !refresh {
		if _, err := bin.root.Lstat(binary); !errors.Is(err, os.ErrNotExist) {
			if err != nil {
				return err
			}
			return fmt.Errorf("refusing to overwrite an unmanaged executable at %s", filepath.Join(bin.root.Name(), binary))
		}
	}
	path, err := hookExecutable()
	if err != nil {
		return err
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	return bin.installFile(binary, file, true)
}

func readOpenCodeFile(dir *pluginDir, name string) ([]byte, error) {
	if err := dir.check(); err != nil {
		return nil, err
	}
	info, err := dir.root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("expected a regular file at %s", filepath.Join(dir.root.Name(), name))
	}
	return dir.root.ReadFile(name)
}

func removeLegacyOpenCodePlugin(home, base, name string) error {
	dir, err := openCodeConfig(home, filepath.Join(base, "plugins"))
	if err != nil {
		return err
	}
	defer dir.close()
	old, err := readOpenCodeFile(dir, name)
	if err != nil || !generatedOpenCodePlugin(old) {
		return err
	}
	if err := dir.check(); err != nil {
		return err
	}
	return dir.root.Remove(name)
}

// Compare the entire generated adapter, allowing only the installed binary to vary.
func generatedOpenCodePlugin(content []byte) bool {
	const prefix = "\nconst binary = "
	before, rest, embedded := strings.Cut(string(content), prefix)
	if embedded {
		literal, after, ok := strings.Cut(rest, "\n")
		var path string
		if !ok || json.Unmarshal([]byte(literal), &path) != nil || !filepath.IsAbs(path) {
			return false
		}
		encoded, _ := json.Marshal(path)
		if literal != string(encoded) {
			return false
		}
		template := before + prefix + `"__BUILD_BRIEF__"` + "\n" + after
		if template == openCodeTemplate {
			return true
		}
		return fmt.Sprintf("%x", sha256.Sum256([]byte(template))) == "ca3bb674c3c634630a24a9bf9391149f73bbc1ee1dccc03dc429bcada9db58bd"
	}
	// Released adapters before v0.3 used PATH and had no installation-specific fields.
	switch fmt.Sprintf("%x", sha256.Sum256(content)) {
	case "c69b320e6f018dc1242d7fed370c1b1f2d187a3568a42d468f3b1028cee7cf2f", // through v0.2.0
		"dbf0f993c145825d63fa5daea9cece8d591f92821032ad5a7dd225bc7a8819b2", // v0.2.1
		"df64690df69bbc7327cd55f2f48e38c3d840f985a3978e5bfd0a5f63cb6ed4c7": // before v0.3.0
		return true
	}
	return false
}
