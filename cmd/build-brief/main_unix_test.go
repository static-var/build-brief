//go:build !windows

package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestHookClosedStdout(t *testing.T) {
	if os.Getenv("BUILD_BRIEF_CLOSED_STDOUT_HELPER") == "1" {
		os.Args = []string{"build-brief", "hook", "claude"}
		main()
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	reader.Close()
	defer writer.Close()
	var stderr bytes.Buffer
	cmd := exec.Command(os.Args[0], "-test.run=^TestHookClosedStdout$")
	cmd.Env = append(os.Environ(), "BUILD_BRIEF_CLOSED_STDOUT_HELPER=1", "PATH="+t.TempDir())
	cmd.Stdin = strings.NewReader(`{"tool_name":"Bash","tool_input":{"command":"gradle test"}}`)
	cmd.Stdout = writer
	cmd.Stderr = &stderr
	err = cmd.Run()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 2 || !strings.Contains(stderr.String(), "write hook denial:") {
		t.Fatalf("expected blocking write error, got %v: %s", err, &stderr)
	}
}
