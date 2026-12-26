package install

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A persistent plugin cannot live under a shared temporary directory.
func openCodeTestHome(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "linux" {
		home, err := os.UserHomeDir()
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("TMPDIR", home)
	}
	return t.TempDir()
}

func TestOpenCodeInstallProtectsCustomFiles(t *testing.T) {
	if !pluginPermissionsSupported {
		t.Skip("requires permission checks")
	}
	home := openCodeTestHome(t)
	setFakeHome(t, home)
	config := filepath.Join(home, "custom")
	target := filepath.Join(config, "AGENTS.md")
	plugin := filepath.Join(config, "plugins", "build-brief.ts")
	legacy := filepath.Join(home, ".opencode", "plugins", "build-brief.ts")
	tool := DetectedTool{Tool: Tool{GlobalTargets: []string{target}}, PreferredTarget: target}
	for _, path := range []string{plugin, legacy} {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("user plugin"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := installOpenCodePlugin(tool, false); err == nil {
		t.Fatal("accepted a custom plugin")
	}
	if got, err := os.ReadFile(plugin); err != nil || string(got) != "user plugin" {
		t.Fatalf("changed custom plugin: %q, %v", got, err)
	}
	if err := os.Remove(plugin); err != nil {
		t.Fatal(err)
	}
	// A failed installation can leave a helper behind from the two-file installer.
	// A retry must never overwrite or execute that file.
	leftover := filepath.Join(config, ".build-brief", "build-brief")
	if runtime.GOOS == "windows" {
		leftover += ".exe"
	}
	if err := os.MkdirAll(filepath.Dir(leftover), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(leftover, []byte("unmanaged"), 0600); err != nil {
		t.Fatal(err)
	}
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	image, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var installed string
	for range 2 {
		if _, err := installOpenCodePlugin(tool, false); err != nil {
			t.Fatal(err)
		}
		source, err := os.ReadFile(plugin)
		if err != nil {
			t.Fatal(err)
		}
		name := activeOpenCodeHelper(source, filepath.Dir(leftover))
		if name == "" || (installed != "" && installed != name) {
			t.Fatalf("unexpected managed helper %q, previous %q", name, installed)
		}
		installed = name
		copy, err := os.ReadFile(filepath.Join(filepath.Dir(leftover), name))
		if err != nil || !bytes.Equal(copy, image) {
			t.Fatalf("installed helper does not match the running program: %v", err)
		}
		if got, err := os.ReadFile(leftover); err != nil || string(got) != "unmanaged" {
			t.Fatalf("changed residual file: %q, %v", got, err)
		}
	}
	if got, err := os.ReadFile(legacy); err != nil || string(got) != "user plugin" {
		t.Fatalf("changed legacy custom plugin: %q, %v", got, err)
	}
}

func TestOpenCodeInstallRejectsLinkedFiles(t *testing.T) {
	for _, path := range []string{"plugins/build-brief.ts", "AGENTS.md"} {
		t.Run(path, func(t *testing.T) {
			home := openCodeTestHome(t)
			setFakeHome(t, home)
			config := filepath.Join(home, "custom")
			target := filepath.Join(config, "AGENTS.md")
			if err := os.MkdirAll(filepath.Join(config, "plugins"), 0700); err != nil {
				t.Fatal(err)
			}
			other := filepath.Join(t.TempDir(), "unrelated")
			if err := os.WriteFile(other, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(other, filepath.Join(config, path)); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			tool := DetectedTool{Tool: Tool{ID: "opencode", GlobalTargets: []string{target}, SupportsPlugin: true}, PreferredTarget: target}
			if _, failures := InstallGlobal([]DetectedTool{tool}); len(failures) == 0 {
				t.Fatal("accepted linked file")
			}
			if got, err := os.ReadFile(other); err != nil || string(got) != "original" {
				t.Fatalf("changed unrelated file: %q, %v", got, err)
			}
		})
	}
}

func TestOpenCodeRecognizesOnlyGeneratedAdapters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "quoted & \"location\"", "build-brief")
	original := openCodePluginSource(path)
	if strings.Contains(original, "\r") {
		t.Fatal("adapter source depends on checkout line endings")
	}
	windows := strings.ReplaceAll(original, "\n", "\r\n")
	for _, source := range []string{original, windows} {
		if !generatedOpenCodePlugin([]byte(source)) {
			t.Fatal("failed to recognize the generated adapter")
		}
	}
	for _, custom := range []string{original + "// local change", windows + "// local change", openCodePluginSource("relative"), openCodePluginSource(""), openCodeTemplate} {
		if generatedOpenCodePlugin([]byte(custom)) {
			t.Fatal("mistook an edited or invalid adapter for a managed one")
		}
	}
}

func TestOpenCodeCustomProfileLeavesDefaultAndLegacyAlone(t *testing.T) {
	if !pluginPermissionsSupported {
		t.Skip("requires permission checks")
	}
	home := openCodeTestHome(t)
	setFakeHome(t, home)
	t.Setenv("OPENCODE_CONFIG_DIR", filepath.Join(home, "alternate"))
	t.Setenv("PATH", home)
	for _, dir := range []string{".opencode", ".config/opencode", "alternate"} {
		if err := os.MkdirAll(filepath.Join(home, dir, "plugins"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	previous := openCodePluginSource(filepath.Join(home, "previous version", "build-brief"))
	for _, dir := range []string{".opencode", ".config/opencode"} {
		if err := os.WriteFile(filepath.Join(home, dir, "plugins", "build-brief.ts"), []byte(previous), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, dir, "AGENTS.md"), []byte("untouched"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	install := func() {
		t.Helper()
		tools, err := DetectGlobalTools()
		if err != nil {
			t.Fatal(err)
		}
		for _, tool := range tools {
			if tool.Tool.ID == "opencode" {
				if _, err := installOpenCodePlugin(tool, false); err != nil {
					t.Fatal(err)
				}
				return
			}
		}
		t.Fatal("OpenCode not detected")
	}
	install()
	for _, dir := range []string{".opencode", ".config/opencode"} {
		for name, want := range map[string]string{"AGENTS.md": "untouched", "plugins/build-brief.ts": previous} {
			if got, err := os.ReadFile(filepath.Join(home, dir, name)); err != nil || string(got) != want {
				t.Fatalf("changed %s/%s: %v", dir, name, err)
			}
		}
	}
	t.Setenv("OPENCODE_CONFIG_DIR", filepath.Join(home, ".config", "opencode")+string(filepath.Separator))
	t.Setenv("XDG_CONFIG_HOME", "")
	install()
	if _, err := os.Stat(filepath.Join(home, ".opencode", "plugins", "build-brief.ts")); !os.IsNotExist(err) {
		t.Fatalf("legacy adapter was not migrated: %v", err)
	}
}

func TestOpenCodeRefusesReplaceablePaths(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("Unix permissions")
	}
	root := openCodeTestHome(t)
	home := filepath.Join(root, "profiles", "local")
	dir := filepath.Join(root, "installs", "bin")
	for _, p := range []string{home, dir} {
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	setFakeHome(t, home)
	binary := filepath.Join(dir, "build-brief")
	if err := os.WriteFile(binary, []byte("test"), 0700); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(home, ".config", "opencode")
	tool := DetectedTool{Tool: Tool{GlobalTargets: []string{filepath.Join(config, "AGENTS.md")}}}
	for _, unsafe := range []string{filepath.Dir(home), filepath.Dir(dir), binary} {
		if err := os.Chmod(unsafe, 0777); err != nil {
			t.Fatal(err)
		}
		if unsafe == filepath.Dir(home) {
			if _, err := installOpenCodePlugin(tool, false); err == nil {
				t.Fatalf("accepted writable home ancestor %s", unsafe)
			}
		} else if f, err := openCheckedOpenCodePath(binary, true); err == nil {
			f.Close()
			t.Fatalf("accepted replaceable path %s", unsafe)
		}
		if err := os.Chmod(unsafe, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(filepath.Dir(home), os.ModeSticky|0777); err != nil {
		t.Fatal(err)
	}
	if _, err := installOpenCodePlugin(tool, false); err == nil {
		t.Fatal("accepted a sticky writable ancestor")
	}
	if err := os.Chmod(filepath.Dir(home), 0700); err != nil {
		t.Fatal(err)
	}
	if dir, err := openCodeConfig(home, filepath.Join(home, "invalid-\xff")); err == nil {
		dir.close()
		t.Fatal("accepted a path that JSON would change")
	}
	if _, err := os.Stat(filepath.Join(config, "plugins", "build-brief.ts")); !os.IsNotExist(err) {
		t.Fatalf("published unsafe adapter: %v", err)
	}
	if _, err := installOpenCodePlugin(tool, false); err != nil {
		t.Fatal(err)
	}
}
