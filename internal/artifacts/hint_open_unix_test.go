//go:build darwin || linux

package artifacts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestDirectHintReportsBundleOpenFailure(t *testing.T) {
	// Limit descriptors only in the child. The open checkout can still
	// stat a direct child, but cannot open another directory.
	const child = "BUILD_BRIEF_TEST_HINT_OPEN"
	if os.Getenv(child) != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestDirectHintReportsBundleOpenFailure$")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}

	project := t.TempDir()
	path := filepath.Join(project, "Kit.framework")
	writeFile(t, filepath.Join(path, "Kit"), "binary")
	c := newArtifactCollector(project)
	c.pinHints()
	defer c.closeHints()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	var limit unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NOFILE, &limit); err != nil {
		t.Fatal(err)
	}
	low := limit
	low.Cur = 3
	if err := unix.Setrlimit(unix.RLIMIT_NOFILE, &low); err != nil {
		t.Fatal(err)
	}
	defer unix.Setrlimit(unix.RLIMIT_NOFILE, &limit)

	c.sameHintFile(path, info)
	addAvailableHintArtifact(filepath.Join(project, "missing.framework"), project, c)
	c.scope = []string{"other"}
	addAvailableHintArtifact(path, project, c)
	c.scope = nil
	if c.metadata.ErrorCount != 0 {
		t.Fatalf("unexpected error for a probe, missing or out-of-scope hint: %+v", c.metadata)
	}
	addAvailableHintArtifact(path, project, c)
	if c.metadata.ErrorCount != 1 {
		t.Fatalf("expected one available artifact error: %+v", c.metadata)
	}
	addHintArtifact(path, project, time.Time{}, Snapshot{}, c)
	if len(c.artifacts) != 0 || c.metadata.ErrorCount != 2 || len(c.metadata.Errors) != 2 {
		t.Fatalf("expected one error per scan and no unverified artifact: %+v, %+v", c.metadata, c.artifacts)
	}
	for _, message := range c.metadata.Errors {
		if !strings.HasPrefix(message, "Kit.framework: ") || !strings.Contains(message, unix.EMFILE.Error()) {
			t.Errorf("unexpected diagnostic %q", message)
		}
	}
}
