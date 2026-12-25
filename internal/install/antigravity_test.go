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

const pluginPermissionsSupported = runtime.GOOS == "darwin" || runtime.GOOS == "linux" || runtime.GOOS == "windows"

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
		if !pluginPermissionsSupported {
			if _, err := os.Lstat(root); !os.IsNotExist(err) || len(installed) != 0 || len(failures) != 1 {
				t.Fatalf("expected rejection before plugin creation: %v, %v, %v", installed, failures, err)
			}
			return
		}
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

func TestAntigravityRejectsRelocatedPlugin(t *testing.T) {
	if !pluginPermissionsSupported {
		t.Skip("plugin installation requires directory permission checks")
	}
	base := t.TempDir()
	home := filepath.Join(base, "home")
	plugins := filepath.Join(home, "plugins")
	if err := os.MkdirAll(plugins, 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	parent, err := (&pluginDir{root: root}).child("plugins")
	if err != nil {
		t.Fatal(err)
	}
	defer parent.root.Close()
	plugin, err := parent.child("build-brief")
	if err != nil {
		t.Fatal(err)
	}
	defer plugin.root.Close()
	staged, err := plugin.root.OpenFile("staged", os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(base, "moved")
	if err := os.Rename(plugins, moved); err != nil {
		staged.Close()
		if runtime.GOOS == "windows" {
			t.Skipf("cannot move an open directory: %v", err)
		}
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(plugins, "build-brief"), 0o755); err != nil {
		t.Fatal(err)
	}
	replacement := filepath.Join(plugins, "build-brief", "staged")
	if err := os.WriteFile(replacement, []byte("unrelated"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := plugin.replace("hooks.json", []byte("{}")); err == nil {
		t.Error("accepted a relocated plugin directory")
	}
	if err := plugin.publish(staged, "staged", "hooks.json"); err == nil {
		t.Error("published a staged file after the directory moved")
	}
	if entries, err := os.ReadDir(filepath.Join(moved, "build-brief")); err != nil || len(entries) != 0 {
		t.Fatalf("moved directory contains staged files: %v, %v", entries, err)
	}
	if data, err := os.ReadFile(replacement); err != nil || string(data) != "unrelated" {
		t.Fatalf("changed replacement: %q %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(plugins, "build-brief", "hooks.json")); !os.IsNotExist(err) {
		t.Fatalf("published into replacement directory: %v", err)
	}
}

func TestAntigravityRejectsSharedPluginParent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix directory permissions")
	}
	home := t.TempDir()
	setFakeHome(t, home)
	config := filepath.Join(home, ".gemini", "config")
	if err := os.MkdirAll(config, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(config, 0775); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(config, "plugins", "build-brief")
	if err := installAntigravityPlugin(DetectedTool{PreferredTarget: target}, false); err == nil {
		t.Fatal("accepted a group-writable ancestor")
	}
	if entries, err := os.ReadDir(config); err != nil || len(entries) != 0 {
		t.Fatalf("wrote to shared ancestor: %v, %v", entries, err)
	}
}

func TestAntigravityRejectsLinkedDirectories(t *testing.T) {
	for _, path := range []string{".gemini/config", ".gemini/config/plugins/build-brief", ".gemini/config/plugins/build-brief/rules"} {
		t.Run(path, func(t *testing.T) {
			home := t.TempDir()
			setFakeHome(t, home)
			link := filepath.Join(home, path)
			other := filepath.Join(filepath.Dir(link), "other")
			if err := os.MkdirAll(other, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("other", link); err != nil {
				if runtime.GOOS == "windows" {
					t.Skipf("cannot create symlink: %v", err)
				}
				t.Fatal(err)
			}
			root := filepath.Join(home, ".gemini", "config", "plugins", "build-brief")
			if err := installAntigravityPlugin(DetectedTool{PreferredTarget: root}, false); err == nil {
				t.Error("accepted a symlinked directory")
			}
			if entries, err := os.ReadDir(other); err != nil || len(entries) != 0 {
				t.Fatalf("linked directory changed: %v, %v", entries, err)
			}
		})
	}
}

func TestAntigravityReplacesLinkedFiles(t *testing.T) {
	if !pluginPermissionsSupported {
		t.Skip("plugin installation requires directory permission checks")
	}
	for name, link := range map[string]func(string, string) error{"symlink": os.Symlink, "hardlink": os.Link} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			setFakeHome(t, home)
			root := filepath.Join(home, ".gemini", "config", "plugins", "build-brief")
			if err := os.MkdirAll(filepath.Join(root, "rules"), 0o755); err != nil {
				t.Fatal(err)
			}
			outside := filepath.Join(home, "unrelated")
			if err := os.WriteFile(outside, []byte("preserve"), 0o600); err != nil {
				t.Fatal(err)
			}
			files := []string{"hooks.json", "plugin.json", "rules/build-brief.md"}
			for _, file := range files {
				if err := link(outside, filepath.Join(root, file)); err != nil {
					if runtime.GOOS == "windows" && name == "symlink" {
						t.Skipf("cannot create symlink: %v", err)
					}
					t.Fatal(err)
				}
			}
			if err := installAntigravityPlugin(DetectedTool{PreferredTarget: root}, false); err != nil {
				t.Fatal(err)
			}
			if data, err := os.ReadFile(outside); err != nil || string(data) != "preserve" {
				t.Fatalf("linked file changed: %q, %v", data, err)
			}
			for _, file := range files {
				if data, err := os.ReadFile(filepath.Join(root, file)); err != nil || !bytes.Contains(data, []byte("build-brief")) {
					t.Fatalf("%s was not replaced: %q, %v", file, data, err)
				}
			}
		})
	}
}
