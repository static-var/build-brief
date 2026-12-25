package hook

import (
	"encoding/json"
	"os"
	"runtime"
	"strings"
	"testing"

	"build-brief/internal/rewrite"
)

func TestAntigravityRewritesOnlyCommandLine(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := "gradle test -Pnote='one && two'"
	if runtime.GOOS != "windows" {
		command += " && echo done; ./gradlew check"
	}
	payload := mustJSON(map[string]any{
		"hookEventName": "PreToolUse",
		"toolCall": map[string]any{
			"name": "run_command",
			"args": map[string]any{"CommandLine": command, "WaitMsBeforeAsync": 5000, "BypassSandbox": false},
		},
	})
	for _, agent := range []string{Antigravity, Agy} {
		code, stdout, stderr := run(agent, payload)
		if code != 0 || stderr != "" {
			t.Fatalf("%s: exit %d, stderr %q", agent, code, stderr)
		}
		if runtime.GOOS == "windows" {
			if !strings.Contains(stdout, `"decision":"deny"`) || strings.Contains(stdout, "one && two") {
				t.Fatalf("expected guidance without command arguments, got %s", stdout)
			}
			continue
		}
		prefix := rewrite.ShellExecutable(binary)
		want := prefix + " gradle test -Pnote='one && two' && echo done ; " + prefix + " ./gradlew check"
		var response map[string]map[string]string
		if err := json.Unmarshal([]byte(stdout), &response); err != nil || len(response) != 1 ||
			len(response["overwrite"]) != 1 || response["overwrite"]["CommandLine"] != want {
			t.Fatalf("%s: expected only a CommandLine overwrite, got %s", agent, stdout)
		}
	}
}

func TestAntigravityLeavesOtherCallsUnchanged(t *testing.T) {
	for _, payload := range []string{
		"not JSON",
		`{"hookEventName":"PostToolUse","toolCall":{"name":"run_command","args":{"CommandLine":"gradle test"}}}`,
		`{"toolCall":{"name":"read_file","args":{"CommandLine":"gradle test"}}}`,
		`{"toolCall":{"name":"run_command","args":{"commandLine":"gradle test"}}}`,
		`{"toolCall":{"name":"run_command","args":{"CommandLine":42}}}`,
		`{"toolCall":{"name":"run_command","args":{"CommandLine":"build-brief ./gradlew test"}}}`,
		`{"toolCall":{"name":"run_command","args":{"CommandLine":"gradle test | tee output"}}}`,
		`{"toolCall":{"name":"run_command","args":{"CommandLine":"./gradlew.bat test"}}}`,
	} {
		code, stdout, stderr := run(Antigravity, payload)
		if code != 0 || stdout != "{}\n" || stderr != "" {
			t.Errorf("unexpected response to %q: exit %d, stdout %q, stderr %q", payload, code, stdout, stderr)
		}
	}
}
