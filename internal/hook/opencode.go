package hook

import (
	"fmt"
	"io"
	"path/filepath"

	"build-brief/internal/rewrite"
)

// The plugin sends the command on stdin so arguments stay out of the process list.
func runOpenCode(stdin io.Reader, stdout, stderr io.Writer) int {
	data, err := io.ReadAll(stdin)
	if err != nil {
		return 0
	}
	binary, err := hookExecutable()
	if err != nil || !filepath.IsAbs(binary) {
		return 0
	}
	if command, changed := rewrite.GradleInvocations(string(data), binary); changed {
		if _, err := io.WriteString(stdout, command); err != nil {
			fmt.Fprintf(stderr, "build-brief: write hook response: %v\n", err)
			return 2
		}
	}
	return 0
}
