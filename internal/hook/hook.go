// Package hook handles PreToolUse events for agent plugins. It rewrites routine
// Gradle commands or suggests a replacement in the agent's decision format.
package hook

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"build-brief/internal/rewrite"
)

// Agent names accepted by Run, as used in `build-brief hook <agent>`.
const (
	Claude      = "claude"
	Codex       = "codex"
	Copilot     = "copilot"
	Antigravity = "antigravity"
	Agy         = "agy"
	OpenCode    = "opencode"
)

const denyReason = "Routine Gradle command or chain intercepted by build-brief. Insert the following executable before supported Gradle executables, keeping the original arguments and shell operators. Leave pipeline segments and batch launchers unchanged. For availability checks, look up this executable instead of Gradle. Use the quoting for your tool shell. Command text is omitted to protect credentials.\n"

var executable = os.Executable

// Agents lists the supported agent names.
func Agents() []string {
	return []string{Claude, Codex, Copilot, Antigravity, Agy, OpenCode}
}

func hookExecutable() (string, error) {
	binary, err := executable()
	if err != nil && filepath.IsAbs(os.Args[0]) {
		// An absolute launch path validates this exact executable without searching PATH.
		return exec.LookPath(os.Args[0])
	}
	return binary, err
}

// Run handles one hook invocation for agent and returns the process exit code.
// Payloads that cannot be parsed, other tools, and commands without a routine
// Gradle segment leave the agent's normal permission checks in place.
func Run(agent string, stdin io.Reader, stdout, stderr io.Writer) int {
	var parse func([]byte) (string, bool)
	switch agent {
	case Claude:
		parse = claudeCommand
	case Codex:
		parse = codexCommand
	case Copilot:
		parse = copilotCommand
	case OpenCode:
		return runOpenCode(stdin, stdout, stderr)
	case Antigravity, Agy:
		return runAntigravity(stdin, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "build-brief: hook requires one of: %s\n", strings.Join(Agents(), ", "))
		return 2
	}

	payload, err := io.ReadAll(stdin)
	if err != nil {
		return 0
	}
	command, ok := parse(payload)
	if !ok || strings.TrimSpace(command) == "" {
		return 0
	}
	binary, resolveErr := hookExecutable()
	_, changed := rewrite.ShellCommandWithExecutable(command, binary)
	var powerShellChanged bool
	if agent == Codex {
		_, powerShellChanged = rewrite.PowerShellCommandWithExecutable(command, binary)
		// The hook cannot tell which shell interprets the pipe.
		if changed != powerShellChanged && rewrite.AmbiguousPipeline(command) {
			return 0
		}
		if changed && !powerShellChanged && rewrite.HasPowerShellStopParsing(command) {
			// The unidentified tool shell may treat Bash-looking commands as PowerShell literal data.
			return 0
		}
		if powerShellChanged && !changed && !rewrite.HasNativeWindowsWrapper(command) {
			powerShellChanged = false
		}
	}
	if !changed && !powerShellChanged {
		return 0
	}
	// Render only the executable; original command text can contain credentials.
	reason := denyReason + "Bash:\n  " + rewrite.ShellExecutable(binary)
	if agent == Codex {
		reason += "\nPowerShell:\n  " + rewrite.PowerShellExecutable(binary)
	}
	if resolveErr != nil {
		reason = "Routine Gradle command intercepted by build-brief, but its executable path is unavailable. Reinstall build-brief and rerun --global before retrying."
	}

	var output any
	switch agent {
	case Claude:
		output = map[string]any{
			"hookSpecificOutput": map[string]any{
				"hookEventName":            "PreToolUse",
				"permissionDecision":       "deny",
				"permissionDecisionReason": reason,
			},
		}
	case Copilot:
		output = map[string]any{
			"permissionDecision":       "deny",
			"permissionDecisionReason": reason,
		}
	case Codex:
		// Codex blocks the tool call on exit code 2 and shows stderr to the agent.
		fmt.Fprintln(stderr, "[build-brief] "+reason)
		return 2
	}
	if err := writeJSON(stdout, output); err != nil {
		fmt.Fprintf(stderr, "build-brief: write hook denial: %v\n", err)
		return 2
	}
	return 0
}

func claudeCommand(payload []byte) (string, bool) {
	var input map[string]any
	if json.Unmarshal(payload, &input) != nil || input["tool_name"] != "Bash" {
		return "", false
	}
	toolInput, _ := input["tool_input"].(map[string]any)
	command, ok := toolInput["command"].(string)
	return command, ok
}

// codexCommand needs no tool name check: the plugin's hook matcher already
// limits it to Bash.
func codexCommand(payload []byte) (string, bool) {
	var input map[string]any
	if json.Unmarshal(payload, &input) != nil {
		return "", false
	}
	toolInput, _ := input["tool_input"].(map[string]any)
	command, ok := toolInput["command"].(string)
	return command, ok
}

// copilotCommand reads the command from toolArgs, which Copilot sends as a
// JSON-encoded string rather than an object.
func copilotCommand(payload []byte) (string, bool) {
	var input map[string]any
	if json.Unmarshal(payload, &input) != nil {
		return "", false
	}
	toolName, _ := input["toolName"].(string)
	if strings.ToLower(toolName) != "bash" {
		return "", false
	}
	toolArgs, _ := input["toolArgs"].(string)
	var args map[string]any
	if json.Unmarshal([]byte(toolArgs), &args) != nil {
		return "", false
	}
	command, ok := args["command"].(string)
	return command, ok
}

func writeJSON(w io.Writer, value any) error {
	encoder := json.NewEncoder(w)
	// Keep shell operators such as && readable instead of escaping them as \u0026.
	encoder.SetEscapeHTML(false)
	return encoder.Encode(value)
}
