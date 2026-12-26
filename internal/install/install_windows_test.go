//go:build windows

package install

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"build-brief/internal/hook"
)

func TestMain(m *testing.M) {
	if os.Getenv("BUILD_BRIEF_INSTALL_HELPER") == "1" {
		if len(os.Args) == 3 && os.Args[1] == "hook" && os.Args[2] == hook.OpenCode {
			os.Exit(hook.Run(hook.OpenCode, os.Stdin, os.Stdout, os.Stderr))
		}
		fmt.Println(strings.Join(os.Args[1:], "|"))
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestOpenCodeWindowsShellSelection(t *testing.T) {
	node, err := exec.LookPath("node.exe")
	legacy, legacyErr := exec.LookPath("powershell.exe")
	modern, modernErr := exec.LookPath("pwsh.exe")
	if err != nil || legacyErr != nil || modernErr != nil || exec.Command(node, "--experimental-strip-types", "-e", "").Run() != nil {
		const requires = "requires Node with TypeScript support, Windows PowerShell, and pwsh"
		if os.Getenv("BUILD_BRIEF_REQUIRE_OPENCODE_WINDOWS") == "1" {
			t.Fatal(requires)
		}
		t.Skip(requires)
	}
	home := openCodeTestHome(t)
	setFakeHome(t, home)
	profile := filepath.Join(home, "developer's tools")
	target := filepath.Join(profile, "AGENTS.md")
	tool := DetectedTool{Tool: Tool{GlobalTargets: []string{target}}, PreferredTarget: target}
	if _, err := installOpenCodePlugin(tool, false); err != nil {
		t.Fatal(err)
	}
	const check = `import assert from "node:assert/strict"
import { execFileSync } from "node:child_process"
import plugin from "./plugins/build-brief.ts"
let before
await plugin.setup({ shell: { hook: async (name, fn) => {
  assert.equal(name, "create.before")
  before = fn
} } })
const cwd = process.cwd()
const command = "./gradlew test '-Pnote=a|b'"
const shells = process.argv.slice(2)
assert.equal(shells.length, 2)
for (const shell of shells) {
  const call = { command, shell, cwd }
  await before(call)
  assert.ok(call.command.startsWith("& '"), call.command)
  const out = execFileSync(shell, ["-NoProfile", "-NonInteractive", "-Command", call.command], { encoding: "utf8" })
  assert.equal(out.trim(), "./gradlew|test|-Pnote=a|b")
}
for (const shell of ["cmd.exe", "bash.exe", "unknown.exe"]) {
  const call = { command, shell, cwd }
  await before(call)
  assert.equal(call.command, command)
}
assert.deepEqual(await plugin.server({ directory: cwd }), {})
`
	cmd := exec.Command(node, "--experimental-strip-types", "--input-type=module", "-", legacy, modern)
	cmd.Dir = profile
	cmd.Env = append(os.Environ(), "BUILD_BRIEF_INSTALL_HELPER=1")
	cmd.Stdin = strings.NewReader(check)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("OpenCode Windows adapter: %v: %s", err, out)
	}
}

func TestCodexHookCommandThroughCmd(t *testing.T) {
	source, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "Program Files (x86) & tools")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "build-brief.exe")
	if strings.ContainsAny(binary, "%!") {
		t.Skip("temporary directory includes unsupported cmd expansion characters")
	}
	if err := os.WriteFile(binary, content, 0o755); err != nil {
		t.Fatal(err)
	}
	command, err := hookCommand(binary, "codex")
	if err != nil {
		t.Fatal(err)
	}
	interpreter, err := exec.LookPath("cmd.exe")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(interpreter)
	// Match Codex's raw_arg wrapping, which keeps the executable's inner quotes.
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: syscall.EscapeArg(interpreter) + ` /c "` + command + `"`}
	cmd.Env = append(os.Environ(), "BUILD_BRIEF_INSTALL_HELPER=1")
	output, err := cmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(output)) != "hook|codex" {
		t.Fatalf("cmd changed the executable or arguments: %s, %v", output, err)
	}
}
