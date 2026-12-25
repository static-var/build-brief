package hook

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"runtime"

	"build-brief/internal/rewrite"
)

func runAntigravity(stdin io.Reader, stdout, stderr io.Writer) int {
	if err := writeJSON(stdout, antigravityResponse(stdin)); err != nil {
		fmt.Fprintf(stderr, "build-brief: write hook response: %v\n", err)
		return 2
	}
	return 0
}

func antigravityResponse(stdin io.Reader) map[string]any {
	payload, err := io.ReadAll(stdin)
	var input map[string]any
	if err != nil || json.Unmarshal(payload, &input) != nil {
		return map[string]any{}
	}
	if event, ok := input["hookEventName"]; ok && event != "PreToolUse" {
		return map[string]any{}
	}
	call, _ := input["toolCall"].(map[string]any)
	args, _ := call["args"].(map[string]any)
	command, _ := args["CommandLine"].(string)
	if call["name"] != "run_command" || command == "" {
		return map[string]any{}
	}
	binary, err := hookExecutable()
	if err != nil || !filepath.IsAbs(binary) {
		return map[string]any{}
	}
	if runtime.GOOS == "windows" {
		// run_command does not identify the shell. A PowerShell call operator
		// would start a background job or separate commands in other shells.
		if _, changed := rewrite.PowerShellCommandWithExecutable(command, binary); changed {
			return map[string]any{
				"decision": "deny",
				"reason":   "Run this Gradle command with build-brief. In PowerShell, prefix it with " + rewrite.PowerShellExecutable(binary),
			}
		}
	} else if rewritten, changed := rewrite.ShellCommandWithExecutable(command, binary); changed {
		// Only replace CommandLine. Antigravity checks permissions on the new command.
		return map[string]any{"overwrite": map[string]string{"CommandLine": rewritten}}
	}
	return map[string]any{}
}
