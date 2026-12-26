package hook

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"build-brief/internal/rewrite"
)

const mixedChain = "build-brief ./gradlew test && ./gradlew check"

func claudePayload(command any) string {
	return mustJSON(map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": command}})
}

func codexPayload(command any) string {
	return mustJSON(map[string]any{"tool_input": map[string]any{"command": command}})
}

func copilotPayload(command any) string {
	return mustJSON(map[string]any{"toolName": "bash", "toolArgs": mustJSON(map[string]any{"command": command})})
}

func mustJSON(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return string(data)
}

func run(agent, payload string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := Run(agent, strings.NewReader(payload), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestRunDeniesRoutineGradleCommands(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows command chains are left unchanged")
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	prefix := rewrite.ShellExecutable(binary)
	cases := []struct {
		agent, payload string
		decision       func(t *testing.T, stdout []byte) (string, string)
	}{
		{Claude, claudePayload(mixedChain), func(t *testing.T, stdout []byte) (string, string) {
			var output struct {
				HookSpecificOutput struct {
					HookEventName            string `json:"hookEventName"`
					PermissionDecision       string `json:"permissionDecision"`
					PermissionDecisionReason string `json:"permissionDecisionReason"`
				} `json:"hookSpecificOutput"`
			}
			if err := json.Unmarshal(stdout, &output); err != nil {
				t.Fatalf("invalid decision JSON: %v: %s", err, stdout)
			}
			if output.HookSpecificOutput.HookEventName != "PreToolUse" {
				t.Fatalf("unexpected hook event name: %s", stdout)
			}
			return output.HookSpecificOutput.PermissionDecision, output.HookSpecificOutput.PermissionDecisionReason
		}},
		{Copilot, copilotPayload(mixedChain), func(t *testing.T, stdout []byte) (string, string) {
			var output struct {
				PermissionDecision       string `json:"permissionDecision"`
				PermissionDecisionReason string `json:"permissionDecisionReason"`
			}
			if err := json.Unmarshal(stdout, &output); err != nil {
				t.Fatalf("invalid decision JSON: %v: %s", err, stdout)
			}
			return output.PermissionDecision, output.PermissionDecisionReason
		}},
	}
	for _, tc := range cases {
		t.Run(tc.agent, func(t *testing.T) {
			code, stdout, stderr := run(tc.agent, tc.payload)
			if code != 0 || stderr != "" {
				t.Fatalf("expected exit 0 without stderr, got %d: %q", code, stderr)
			}
			decision, reason := tc.decision(t, []byte(stdout))
			if decision != "deny" || reason != denyReason+"Bash:\n  "+prefix {
				t.Fatalf("unexpected decision %q, reason %q", decision, reason)
			}
			if strings.Contains(stdout, "\\u0026") {
				t.Fatalf("expected readable shell operators, got %s", stdout)
			}
		})
	}

	t.Run(Codex, func(t *testing.T) {
		code, stdout, stderr := run(Codex, codexPayload(mixedChain))
		if code != 2 || stdout != "" {
			t.Fatalf("expected blocking exit 2 without stdout, got %d: %q", code, stdout)
		}
		if !strings.Contains(stderr, "\n  "+prefix+"\n") {
			t.Fatalf("missing replacement in stderr: %q", stderr)
		}
	})
}

func TestRunAllowsEverythingElse(t *testing.T) {
	cases := []struct{ name, agent, payload string }{
		{"claude non-Gradle command", Claude, claudePayload("ls -la")},
		{"claude wrapped command", Claude, claudePayload("build-brief ./gradlew test")},
		{"claude other tool", Claude, `{"tool_name":"Read","tool_input":{"file_path":"build.gradle"}}`},
		{"claude non-string command", Claude, claudePayload(42)},
		{"claude blank command", Claude, claudePayload("  ")},
		{"claude invalid JSON", Claude, "not json"},
		{"claude empty payload", Claude, ""},
		{"claude wrong-case tool name key", Claude, `{"TOOL_NAME":"Bash","tool_input":{"command":"./gradlew test"}}`},
		{"claude wrong-case command key", Claude, `{"tool_name":"Bash","tool_input":{"Command":"./gradlew test"}}`},
		{"codex non-Gradle command", Codex, codexPayload("ls -la")},
		{"codex non-object tool input", Codex, `{"tool_input":"./gradlew test"}`},
		{"codex wrong-case tool input key", Codex, `{"TOOL_INPUT":{"command":"./gradlew test"}}`},
		{"codex wrong-case command key", Codex, `{"tool_input":{"Command":"./gradlew test"}}`},
		{"copilot non-Gradle command", Copilot, copilotPayload("ls -la")},
		{"copilot other tool", Copilot, `{"toolName":"view","toolArgs":"{\"path\":\"build.gradle\"}"}`},
		{"copilot invalid tool args", Copilot, `{"toolName":"bash","toolArgs":"./gradlew test"}`},
		{"copilot wrong-case tool name key", Copilot, `{"ToolName":"bash","toolArgs":"{\"command\":\"./gradlew test\"}"}`},
		{"copilot wrong-case command key", Copilot, `{"toolName":"bash","toolArgs":"{\"Command\":\"./gradlew test\"}"}`},
		{"copilot Unicode tool name", Copilot, `{"toolName":"baſh","toolArgs":"{\"command\":\"./gradlew test\"}"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := run(tc.agent, tc.payload)
			if code != 0 || stdout != "" || stderr != "" {
				t.Fatalf("expected silent allow, got %d stdout=%q stderr=%q", code, stdout, stderr)
			}
		})
	}
}

func TestRunAcceptsCopilotToolNameInAnyCase(t *testing.T) {
	payload := mustJSON(map[string]any{"toolName": "Bash", "toolArgs": mustJSON(map[string]any{"command": "./gradlew test"})})
	_, stdout, _ := run(Copilot, payload)
	if !strings.Contains(stdout, `"permissionDecision":"deny"`) {
		t.Fatalf("expected deny decision, got %q", stdout)
	}
}

func TestRunSuggestsAbsoluteReplacementWithoutPath(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	want := rewrite.ShellExecutable(binary)
	for _, tc := range []struct{ agent, payload string }{
		{Claude, claudePayload("gradle test")},
		{Codex, codexPayload("gradle test")},
		{Copilot, copilotPayload("gradle test")},
	} {
		code, stdout, stderr := run(tc.agent, tc.payload)
		if tc.agent == Codex {
			if code != 2 || !strings.Contains(stderr, "\n  "+want+"\n") {
				t.Fatalf("expected absolute Codex replacement, got %d: %s", code, stderr)
			}
			continue
		}
		var decision map[string]any
		if err := json.Unmarshal([]byte(stdout), &decision); err != nil || code != 0 {
			t.Fatalf("%s: invalid decision %q, exit %d: %v", tc.agent, stdout, code, err)
		}
		if tc.agent == Claude {
			decision = decision["hookSpecificOutput"].(map[string]any)
		}
		if decision["permissionDecision"] != "deny" || decision["permissionDecisionReason"] != denyReason+"Bash:\n  "+want {
			t.Fatalf("%s: unexpected replacement: %v", tc.agent, decision)
		}
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) {
	return 0, io.ErrClosedPipe
}

func TestRunBlocksWhenWritingDenialFails(t *testing.T) {
	t.Setenv("PATHEXT", ".EXE")
	for _, tc := range []struct{ agent, payload string }{
		{Claude, claudePayload("gradle test")},
		{Copilot, copilotPayload("gradle test")},
	} {
		var stderr bytes.Buffer
		code := Run(tc.agent, strings.NewReader(tc.payload), failingWriter{}, &stderr)
		if code != 2 || !strings.Contains(stderr.String(), "write hook denial:") {
			t.Fatalf("%s: expected blocking error, got %d: %s", tc.agent, code, &stderr)
		}
	}
	if err := writeJSON(failingWriter{}, map[string]string{"permissionDecision": "deny"}); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("expected original write error, got %v", err)
	}
}

func TestRunFallsBackWhenExecutableLookupFails(t *testing.T) {
	original, originalArgs := executable, os.Args
	executable = func() (string, error) { return "", errors.New("no /proc/self/exe") }
	t.Cleanup(func() {
		executable = original
		os.Args = originalArgs
	})
	t.Setenv("PATH", t.TempDir())
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	os.Args = []string{binary}
	want := rewrite.PowerShellExecutable(binary)
	code, _, stderr := run(Codex, codexPayload("./gradlew test"))
	if code != 2 || !strings.Contains(stderr, "PowerShell:\n  "+want) {
		t.Fatalf("expected the absolute launch path after lookup failure, got %d: %s", code, stderr)
	}
}

func TestRunDeniesWithoutSuggestionWhenTrustedPathIsUnavailable(t *testing.T) {
	original, originalArgs := executable, os.Args
	executable = func() (string, error) { return "", errors.New("no /proc/self/exe") }
	os.Args = []string{"build-brief"}
	t.Cleanup(func() {
		executable = original
		os.Args = originalArgs
	})
	binDir := t.TempDir()
	for _, name := range []string{"build-brief", "build-brief.exe"} {
		if err := os.WriteFile(filepath.Join(binDir, name), nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", binDir)
	for _, tc := range []struct{ agent, payload string }{
		{Claude, claudePayload("gradle test")},
		{Copilot, copilotPayload("gradle test")},
		{Codex, codexPayload("gradle test")},
	} {
		code, stdout, stderr := run(tc.agent, tc.payload)
		if !strings.Contains(stdout+stderr, "executable path is unavailable") || strings.Contains(stdout+stderr, binDir) || (tc.agent == Codex && code != 2) {
			t.Fatalf("%s: expected denial without trusting PATH, got %d: %s%s", tc.agent, code, stdout, stderr)
		}
	}
	if code, stdout, stderr := run(Codex, codexPayload("echo hello")); code != 0 || stdout != "" || stderr != "" {
		t.Fatalf("unexpected denial for unrelated command: %d %s%s", code, stdout, stderr)
	}
}

func TestHooksLeaveBatchScriptsUnchanged(t *testing.T) {
	for _, command := range []string{`.\gradlew.bat test`, `.\GradleW.BAT test`, `cd project; .\gradlew.bat test`, `gradlew.cmd test`, `./gradlew.bat test`} {
		for _, tc := range []struct{ agent, payload string }{{Claude, claudePayload(command)}, {Codex, codexPayload(command)}, {Copilot, copilotPayload(command)}} {
			code, stdout, stderr := run(tc.agent, tc.payload)
			if code != 0 || stdout != "" || stderr != "" {
				t.Fatalf("%s denied a batch script %q: %d %s%s", tc.agent, command, code, stdout, stderr)
			}
		}
	}
}

func TestHookDiagnosticsOmitPropertyValues(t *testing.T) {
	t.Setenv("PATHEXT", ".EXE")
	for _, flag := range []string{"-Ppassword=", "-P password=", "-Dpassword=", "-D password=", "--project-prop=password=", "--project-prop password=", "--system-prop=password=", "--system-prop password=", "-'P'password=", `-"D"password=`} {
		command := "gradle test " + flag + "unique-secret"
		for _, tc := range []struct{ agent, payload string }{{Claude, claudePayload(command)}, {Codex, codexPayload(command)}, {Copilot, copilotPayload(command)}} {
			code, stdout, stderr := run(tc.agent, tc.payload)
			if strings.Contains(stdout+stderr, "unique-secret") || !strings.Contains(stdout+stderr, "keeping the original arguments") || (tc.agent == Codex && code != 2) {
				t.Fatalf("%s: unexpected property diagnostic: %d %s%s", tc.agent, code, stdout, stderr)
			}
		}
	}
}

func TestCodexAllowsAmbiguousEscapedSeparators(t *testing.T) {
	for _, command := range []string{
		`gradle test -Pnote=a\|Out-String`,
		"gradle test -Pnote=a`|cat",
		`gradle test “it's” | Select-String “that's”`,
		`/bin/echo --% it’s literal; gradle test`,
		`/bin/false \'start || gradle test || echo end\'`,
	} {
		if code, stdout, stderr := run(Codex, codexPayload(command)); code != 0 || stdout != "" || stderr != "" {
			t.Fatalf("denied a possible pipeline %q: %d %s%s", command, code, stdout, stderr)
		}
	}
	for _, command := range []string{`echo hello\;gradle test`, `echo hello\;.\gradlew.bat test`, `echo done # then run; .\gradlew.bat test`, `Write-Output done; <# note; .\gradlew test; #>`, `echo hello\;gradle test; command -v .\gradlew.bat`, `/bin/echo --% literal; gradle test`} {
		code, stdout, stderr := run(Codex, codexPayload(command))
		if code != 0 || stdout != "" || stderr != "" {
			t.Fatalf("denied an unrelated Bash command %q: %d %s%s", command, code, stdout, stderr)
		}
	}
}

func TestCodexDeniesStaticBashEnvironmentPrefix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows environment-prefixed commands are left unchanged")
	}
	for _, command := range []string{
		"JAVA_HOME=/opt/jdk ./gradlew test",
		"JAVA_HOME=/opt/jdk ./gradlew test '-Pnote=a|b'",
		"JAVA_HOME=/opt/jdk ./gradlew test '-Pnote=a||b' || echo end",
		"echo ok | cat && JAVA_HOME=/opt/jdk gradle test",
	} {
		if code, _, stderr := run(Codex, codexPayload(command)); code != 2 {
			t.Fatalf("allowed %q: %d %s", command, code, stderr)
		}
	}
}

func TestHookRetryGuidancePreservesPipelines(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows chains are left unchanged")
	}
	const command = "gradle test -Ppassword=unique-secret | tee build.log; gradle check"
	for _, tc := range []struct{ agent, payload string }{{Claude, claudePayload(command)}, {Codex, codexPayload(command)}, {Copilot, copilotPayload(command)}} {
		code, stdout, stderr := run(tc.agent, tc.payload)
		if !strings.Contains(stdout+stderr, "Leave pipeline segments and batch launchers unchanged") || strings.Contains(stdout+stderr, "unique-secret") || strings.Contains(stdout+stderr, "build.log") || (tc.agent == Codex && code != 2) {
			t.Fatalf("%s: unexpected pipeline retry guidance: %d %s%s", tc.agent, code, stdout, stderr)
		}
	}
}

func TestRunRejectsUnknownAgent(t *testing.T) {
	code, stdout, stderr := run("vim", claudePayload("./gradlew test"))
	if code != 2 || stdout != "" || !strings.Contains(stderr, "claude, codex, copilot") {
		t.Fatalf("expected usage error, got %d stdout=%q stderr=%q", code, stdout, stderr)
	}
}
