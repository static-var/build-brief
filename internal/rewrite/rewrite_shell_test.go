package rewrite

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	if os.Getenv("BUILD_BRIEF_REWRITE_HELPER") == "1" {
		fmt.Println(strings.Join(os.Args[1:], "\n"))
		os.Exit(0)
	}
	// Unit fixtures model native executables; batch launchers have separate Windows coverage.
	if runtime.GOOS == "windows" {
		os.Setenv("PATHEXT", ".EXE")
	}
	os.Exit(m.Run())
}

func TestPowerShellReplacementInvokesExecutable(t *testing.T) {
	powerShell, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("pwsh unavailable")
	}
	source, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "tools & $HOME 'quoted'")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "build-brief")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	if err := os.WriteFile(binary, content, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ input, want string }{
		{`./gradlew test '-Pnote=$HOME & ''quoted'''`, "./gradlew\ntest\n-Pnote=$HOME & 'quoted'\n"},
		{"gradle --include-build a`;b test", "gradle\n--include-build\na;b\ntest\n"},
		{`.\gradlew test`, ".\\gradlew\ntest\n"},
		{`.\GradleW test`, ".\\GradleW\ntest\n"},
		{"gradle test a` ", "gradle\ntest\na \n"},
		{`gradle --% test -Pnote=a;gradle check`, "gradle\ntest\n-Pnote=a;gradle\ncheck\n"},
		{"Write-Output hello` #literal; gradle test", "hello #literal\ngradle\ntest\n"},
		{`gradle test '-Pnote=$(not code);gradle check'`, "gradle\ntest\n-Pnote=$(not code);gradle check\n"},
	} {
		if runtime.GOOS == "windows" && strings.Contains(tc.input, "Write-Output") {
			continue
		}
		command, _ := PowerShellCommandWithExecutable(tc.input, binary)
		cmd := exec.Command(powerShell, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", command)
		cmd.Env = append(os.Environ(), "BUILD_BRIEF_REWRITE_HELPER=1")
		output, err := cmd.CombinedOutput()
		if err != nil || strings.ReplaceAll(string(output), "\r\n", "\n") != tc.want {
			t.Fatalf("PowerShell changed the executable or arguments for %q: %s, %v", tc.input, output, err)
		}
	}
}
