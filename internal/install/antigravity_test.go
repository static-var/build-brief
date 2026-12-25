package install

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"build-brief/internal/hook"
)

func detectedAntigravity(t *testing.T) []DetectedTool {
	t.Helper()
	tools, err := DetectGlobalTools()
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools {
		if tool.Tool.ID == hook.Antigravity {
			return []DetectedTool{tool}
		}
	}
	return nil
}

func TestDetectAntigravity(t *testing.T) {
	for _, signal := range []string{"agy", "antigravity", ".gemini/antigravity-cli", ".gemini/antigravity-ide"} {
		t.Run(signal, func(t *testing.T) {
			home := t.TempDir()
			setFakeHome(t, home)
			t.Setenv("PATH", home)
			path := filepath.Join(home, signal)
			if signal == "agy" || signal == "antigravity" {
				if runtime.GOOS == "windows" {
					path += ".exe"
					t.Setenv("PATHEXT", ".EXE")
				}
				if err := os.WriteFile(path, nil, 0o755); err != nil {
					t.Fatal(err)
				}
			} else if err := os.MkdirAll(path, 0o755); err != nil {
				t.Fatal(err)
			}
			if detectedAntigravity(t) == nil {
				t.Fatalf("did not detect %s", signal)
			}
		})
	}
}

func TestInstallAntigravityPlugin(t *testing.T) {
	home := t.TempDir()
	setFakeHome(t, home)
	t.Setenv("PATH", home)
	config := filepath.Join(home, ".gemini", "config")
	if err := os.MkdirAll(config, 0o755); err != nil {
		t.Fatal(err)
	}
	shared := []string{filepath.Join(home, ".gemini", "GEMINI.md"), filepath.Join(config, "hooks.json")}
	for _, file := range shared {
		if err := os.WriteFile(file, []byte("unrelated"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if detectedAntigravity(t) != nil {
		t.Fatal("shared Gemini files triggered Antigravity detection")
	}
	if err := os.Mkdir(filepath.Join(home, ".gemini", "antigravity"), 0o755); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(config, "plugins", "build-brief")
	var menu bytes.Buffer
	selected, err := PromptForSelection(strings.NewReader("all\n"), &menu, detectedAntigravity(t))
	if err != nil || !strings.Contains(menu.String(), root) {
		t.Fatalf("missing plugin target: %s, %v", &menu, err)
	}
	original := executable
	t.Cleanup(func() { executable = original })
	for _, name := range []string{"initial", "new & moved"} {
		binary := filepath.Join(home, name)
		if err := os.WriteFile(binary, nil, 0o755); err != nil {
			t.Fatal(err)
		}
		executable = func() (string, error) { return binary, nil }
		installed, failures := InstallGlobal(selected)
		if len(failures) != 0 || len(installed) != 1 || !strings.Contains(installed[0], root) {
			t.Fatalf("installed %v, failures %v", installed, failures)
		}
		content, err := os.ReadFile(filepath.Join(root, "hooks.json"))
		if err != nil {
			t.Fatal(err)
		}
		var hooks map[string]struct {
			PreToolUse []struct {
				Matcher string
				Hooks   []struct{ Type, Command string }
			}
		}
		if err := json.Unmarshal(content, &hooks); err != nil {
			t.Fatal(err)
		}
		groups := hooks["build-brief"].PreToolUse
		if len(groups) != 1 || groups[0].Matcher != "run_command" || len(groups[0].Hooks) != 1 {
			t.Fatalf("wrong hook registration: %s", content)
		}
		resolved, err := filepath.EvalSymlinks(binary)
		if err != nil {
			t.Fatal(err)
		}
		entry := groups[0].Hooks[0]
		if entry.Type != "command" || entry.Command != `"`+resolved+`" hook antigravity` {
			t.Fatalf("wrong hook command: %s", content)
		}
	}
	manifest, err := os.ReadFile(filepath.Join(root, "plugin.json"))
	var plugin map[string]string
	if err != nil || json.Unmarshal(manifest, &plugin) != nil || plugin["name"] != "build-brief" {
		t.Fatalf("wrong manifest: %s, %v", manifest, err)
	}
	rule, err := os.ReadFile(filepath.Join(root, "rules", "build-brief.md"))
	if err != nil || !bytes.HasPrefix(rule, []byte("---\ntrigger: always_on\n---\n")) || !bytes.Contains(rule, []byte("run_command")) || bytes.Count(rule, []byte(blockStart)) != 1 {
		t.Fatalf("wrong rule: %s, %v", rule, err)
	}
	for _, file := range shared {
		if data, err := os.ReadFile(file); err != nil || string(data) != "unrelated" {
			t.Fatalf("changed %s: %s, %v", file, data, err)
		}
	}
}

func TestAntigravityRejectsMissingTarget(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := installAntigravityPlugin(DetectedTool{}, false); err == nil {
		t.Fatal("accepted an empty plugin directory")
	}
}
