//go:build windows

package hook

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"build-brief/internal/rewrite"
)

func TestWindowsHooksAllowUnsupportedLaunchers(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"gradle.bat", "gradlew.bat"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("@echo off\r\nexit /b 0\r\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
	t.Setenv("PATHEXT", ".BAT;.CMD;.EXE")
	if err := os.Mkdir(filepath.Join(dir, "subproject"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "gradlew.bat"), filepath.Join(dir, "subproject", "gradlew.bat")); err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "gradlew.exe"), content, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"gradle test", `cd subproject && .\gradlew test`, `.\gradlew -test.run=NoTestsMatchThisFixture`} {
		if output, err := exec.Command("cmd.exe", "/c", command).CombinedOutput(); err != nil {
			t.Fatalf("original batch fixture failed: %v: %s", err, output)
		}
		for _, tc := range []struct{ agent, payload string }{{Claude, claudePayload(command)}, {Codex, codexPayload(command)}, {Copilot, copilotPayload(command)}} {
			if code, stdout, stderr := run(tc.agent, tc.payload); code != 0 || stdout != "" || stderr != "" {
				t.Fatalf("%s denied implicit batch command %q: %d %s%s", tc.agent, command, code, stdout, stderr)
			}
		}
	}
	if err := os.Remove(filepath.Join(dir, "gradle.bat")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "gradle.exe"), content, 0o700); err != nil {
		t.Fatal(err)
	}
	command := "gradle -test.run=NoTestsMatchThisFixture"
	if output, err := exec.Command("cmd.exe", "/c", command).CombinedOutput(); err != nil {
		t.Fatalf("original native fixture failed: %v: %s", err, output)
	}
	if code, stdout, stderr := run(Codex, codexPayload(command)); code != 0 || stdout != "" || stderr != "" {
		t.Fatalf("denied a current-directory native launcher: %d %s%s", code, stdout, stderr)
	}
	pathDir := t.TempDir()
	if err := os.Rename(filepath.Join(dir, "gradle.exe"), filepath.Join(pathDir, "gradle.exe")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", pathDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, terminated := range []string{command + ";", command + "; # comment"} {
		if code, _, stderr := run(Codex, codexPayload(terminated)); code != 2 {
			t.Fatalf("allowed a supported native launcher with a statement terminator: %d %s", code, stderr)
		}
	}
	const chain = "gradle test & echo done"
	if got, changed := rewrite.ShellCommandWithExecutable(chain, binary); changed || got != chain {
		t.Fatalf("rewrote a Windows single-ampersand chain: %q, %t", got, changed)
	}
	if code, stdout, stderr := run(Codex, codexPayload(chain)); code != 0 || stdout != "" || stderr != "" {
		t.Fatalf("denied a Windows single-ampersand chain: %d %s%s", code, stdout, stderr)
	}
	for _, command := range []string{`gradle test '-Pnote=&'`, `gradle test "-Pnote=&"`, `gradle test value\&suffix`, `gradle test 2>&1`, `gradle test &> build.log`} {
		if got, changed := rewrite.ShellCommandWithExecutable(command, binary); !changed {
			t.Fatalf("mistook data or redirection for a Windows chain: %q", got)
		}
	}
}
