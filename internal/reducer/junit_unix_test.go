//go:build linux || darwin

package reducer

import (
	"bytes"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestJUnitReportRejectsPipeWithoutWriter(t *testing.T) {
	pipe := filepath.Join(t.TempDir(), "TEST-result.xml")
	if err := syscall.Mkfifo(pipe, 0600); err != nil {
		t.Fatal(err)
	}
	root := openTestProject(t, filepath.Dir(pipe))
	defer root.Close()
	done := make(chan error, 1)
	go func() {
		_, _, err := readJUnitReport(rootedReport{root: root, rel: filepath.Base(pipe)}, new(bytes.Buffer))
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("accepted a pipe as a test report")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("opening a test report waited for a pipe writer")
	}
}

func TestJUnitCheckoutWithSymlinkBeforeParent(t *testing.T) {
	project := t.TempDir()
	build := filepath.Join(project, "app", "build")
	writeGeneratedFile(t, filepath.Join(build, "test-results", "test", "TEST-Local.xml"), "<testsuite/>")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(filepath.Join(project, "app"), link); err != nil {
		t.Skip(err)
	}
	checkout := link + "/.."
	if err := os.Chmod(build, 0111); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = os.Chmod(build, 0700) })
	for _, mode := range []string{"scoped", "unscoped"} {
		t.Run(mode, func(t *testing.T) {
			inv := analyzeSemanticInvocation([]string{"test"})
			if mode == "scoped" {
				inv.observeTask("> Task :app:test")
			}
			roots := &checkoutRoot{}
			defer roots.close()
			got := selectJUnitReportFilesWithRoot(checkout, time.Now().Add(-time.Minute), false, inv, roots)
			if len(got.files) != 1 || got.files[0] != checkout+"/app/build/test-results/test/TEST-Local.xml" || got.errorCount != 0 {
				t.Fatalf("lost checkout report: %+v", got)
			}
			data, _, err := readJUnitReport(got.rootedFiles[got.files[0]], new(bytes.Buffer))
			if err != nil || string(data) != "<testsuite/>" {
				t.Fatalf("wrong report: %q, %v", data, err)
			}
		})
	}
}
