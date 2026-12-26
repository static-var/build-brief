package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"build-brief/internal/gradle"
	"build-brief/internal/runner"
)

func TestRawModeSetsSkipArtifactSnapshot(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "raw.log")
	if err := os.WriteFile(logPath, []byte("BUILD SUCCESSFUL in 1s\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	origRun := runGradle
	t.Cleanup(func() { runGradle = origRun })
	var gotOpts runner.Options
	runGradle = func(_ context.Context, _ gradle.Command, _ string, opts runner.Options) (runner.Result, error) {
		gotOpts = opts
		return runner.Result{ExitCode: 0, RawLogPath: logPath}, nil
	}

	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, ".config"))
	t.Setenv("APPDATA", dir)

	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"--mode", "raw", "--project-dir", dir, "--gradle", os.Args[0], "assemble"}, strings.NewReader(""), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("unexpected exit %d stderr=%q", code, stderr.String())
	}
	if !gotOpts.SkipArtifactSnapshot {
		t.Fatalf("expected SkipArtifactSnapshot=true in raw mode")
	}
}

func TestCIModeSkipsUnusedTokenEstimation(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "ci.log")
	if err := os.WriteFile(logPath, []byte("> Task :app:assemble UP-TO-DATE\nBUILD SUCCESSFUL in 1s\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	origRun := runGradle
	origEstimate := estimateFileTokens
	t.Cleanup(func() {
		runGradle = origRun
		estimateFileTokens = origEstimate
	})

	runGradle = func(_ context.Context, _ gradle.Command, _ string, opts runner.Options) (runner.Result, error) {
		if opts.SkipArtifactSnapshot {
			t.Fatalf("expected SkipArtifactSnapshot=false in human CI mode")
		}
		return runner.Result{ExitCode: 0, RawLogPath: logPath}, nil
	}
	estimateFileTokens = func(string) (int, error) {
		t.Fatalf("estimateFileTokens should not be called in --ci mode")
		return 0, nil
	}

	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"--ci", "--project-dir", dir, "--gradle", os.Args[0], "assemble"}, strings.NewReader(""), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("unexpected exit %d stderr=%q", code, stderr.String())
	}
	if !bytes.Contains(stdout.Bytes(), []byte("BUILD SUCCESSFUL")) {
		t.Fatalf("unexpected stdout: %q", stdout.String())
	}
}
