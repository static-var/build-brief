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
)

func TestMain(m *testing.M) {
	if os.Getenv("BUILD_BRIEF_INSTALL_HELPER") == "1" {
		fmt.Println(strings.Join(os.Args[1:], "|"))
		os.Exit(0)
	}
	os.Exit(m.Run())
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
