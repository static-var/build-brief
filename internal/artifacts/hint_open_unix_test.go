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
	nested := filepath.Join(project, "module", "Kit.framework")
	writeFile(t, filepath.Join(nested, "Kit"), "binary")
	alias := filepath.Join(project, "kit.framework")
	want := []string{"Kit.framework", "module/Kit.framework"}
	if _, err := os.Lstat(alias); os.IsNotExist(err) {
		writeFile(t, filepath.Join(alias, "kit"), "distinct")
		want = append(want, "kit.framework")
	} else if err != nil {
		t.Fatal(err)
	}
	hints, truncated := resolveScanHints(project, []string{"Kit.framework", path, "module/Kit.framework", nested, "kit.framework"})
	if truncated {
		t.Fatal("unexpected hint truncation")
	}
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
	for _, mode := range []string{"available", "generated"} {
		t.Run(mode, func(t *testing.T) {
			c := newArtifactCollector(project)
			c.pinHints()
			defer c.closeHints()
			scan := func(hint string) {
				if mode == "available" {
					addAvailableHintArtifact(hint, project, c)
				} else {
					addHintArtifact(hint, project, time.Time{}, Snapshot{}, c)
				}
			}
			if err := unix.Setrlimit(unix.RLIMIT_NOFILE, &low); err != nil {
				t.Fatal(err)
			}
			defer unix.Setrlimit(unix.RLIMIT_NOFILE, &limit)
			c.sameHintFile(path, info)
			scan(filepath.Join(project, "missing.framework"))
			c.scope = []string{"other"}
			scan(path)
			c.scope = nil
			if c.metadata.ErrorCount != 0 {
				t.Fatalf("unexpected error for a probe, missing or out-of-scope hint: %+v", c.metadata)
			}
			for _, hint := range hints {
				scan(hint)
			}
			if err := unix.Setrlimit(unix.RLIMIT_NOFILE, &limit); err != nil {
				t.Fatal(err)
			}
			if len(c.artifacts) != 0 || c.metadata.ErrorCount != len(want) || len(c.metadata.Errors) != len(want) {
				t.Fatalf("expected one error per bundle and no unverified artifacts: %+v, %+v", c.metadata, c.artifacts)
			}
			for i, name := range want {
				message := c.metadata.Errors[i]
				if !strings.HasPrefix(message, name+": ") || !strings.Contains(message, unix.EMFILE.Error()) {
					t.Errorf("expected descriptor error for %s, got %q", name, message)
				}
			}
			scan(alias)
			scan(path)
			scan(nested)
			if len(c.artifacts) != len(want) || c.metadata.ErrorCount != len(want) {
				t.Fatalf("retry after restoring descriptors: %+v, %+v", c.artifacts, c.metadata)
			}
		})
	}
}
