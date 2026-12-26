//go:build linux || darwin

package reducer

import (
	"bytes"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"build-brief/internal/gradle"
	"build-brief/internal/runner"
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
	report := filepath.Join(project, "reports", "result.xml")
	writeGeneratedFile(t, report, "<testsuite/>")
	if err := os.Symlink(report, filepath.Join(build, "test-results", "test", "TEST-Linked.xml")); err != nil {
		t.Skip(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(filepath.Join(project, "app"), link); err != nil {
		t.Skip(err)
	}
	checkout := link + "/.."
	if err := os.Symlink(checkout+"/reports/result.xml", filepath.Join(build, "test-results", "test", "TEST-Original.xml")); err != nil {
		t.Fatal(err)
	}
	// The lexically cleaned name points to a different directory. Its
	// report has the same suffix as the valid report in the checkout.
	outside := filepath.Join(filepath.Dir(link), "reports", "result.xml")
	writeGeneratedFile(t, outside, "<testsuite/>")
	if err := os.Symlink(outside, filepath.Join(build, "test-results", "test", "TEST-Outside.xml")); err != nil {
		t.Skip(err)
	}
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
			prefix := checkout + "/app/build/test-results/test/"
			if len(got.files) != 3 || got.errorCount != 1 || got.files[0] != prefix+"TEST-Linked.xml" ||
				got.files[1] != prefix+"TEST-Local.xml" || got.files[2] != prefix+"TEST-Original.xml" {
				t.Fatalf("lost checkout report: %+v", got)
			}
			data, _, err := readJUnitReport(got.rootedFiles[got.files[0]], new(bytes.Buffer))
			if err != nil || string(data) != "<testsuite/>" {
				t.Fatalf("wrong report: %q, %v", data, err)
			}
		})
	}
}

func TestJUnitAbsoluteLinkKeepsCheckoutSpelling(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "real", "project")
	alias := filepath.Join(base, "alias")
	if err := os.Symlink(filepath.Dir(project), alias); err != nil {
		t.Skip(err)
	}
	writeGeneratedFile(t, filepath.Join(project, "reports/result.xml"), "<testsuite/>")
	results := filepath.Join(project, "app/build/test-results/test")
	if err := os.MkdirAll(results, 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(alias, "project/reports/result.xml")
	if err := os.Symlink(target, filepath.Join(results, "TEST-Linked.xml")); err != nil {
		t.Skip(err)
	}
	checkout, err := gradle.ResolveProjectDir(alias + "/project/app/..")
	if err != nil {
		t.Fatal(err)
	}
	roots := &checkoutRoot{}
	defer roots.close()
	got := selectJUnitReportFilesWithRoot(checkout, time.Now().Add(-time.Minute), false, analyzeSemanticInvocation([]string{"test"}), roots)
	if len(got.files) != 1 || got.errorCount != 0 {
		t.Fatalf("lost absolute report through checkout alias: %+v", got)
	}
	data, _, err := readJUnitReport(got.rootedFiles[got.files[0]], new(bytes.Buffer))
	if err != nil || string(data) != "<testsuite/>" {
		t.Fatalf("wrong report: %q, %v", data, err)
	}
}

func TestJUnitCheckoutAliasAfterParentStep(t *testing.T) {
	t.Run("sibling", func(t *testing.T) { testCheckoutAliasAfterParentStep(t, false) })
	t.Run("nested", func(t *testing.T) { testCheckoutAliasAfterParentStep(t, true) })
}

func TestJUnitRetainsOriginalAndCleanCheckoutPaths(t *testing.T) {
	t.Run("interior dot", func(t *testing.T) {
		base := t.TempDir()
		checkout := base + "/./project"
		writeGeneratedFile(t, filepath.Join(checkout, "gradlew"), "#!/bin/sh\n")
		results := filepath.Join(checkout, "app/build/test-results/test")
		if err := os.MkdirAll(results, 0700); err != nil {
			t.Fatal(err)
		}
		prefixes := map[string]string{
			"Single":   checkout + "/",
			"Repeated": checkout + "///",
			"Interior": base + "/.//project///",
			"Dots":     base + "/.//./project/./",
		}
		for name, prefix := range prefixes {
			report := "reports/" + name + ".xml"
			writeGeneratedFile(t, filepath.Join(checkout, report), `<testsuite><testcase name="`+name+`"/></testsuite>`)
			if err := os.Symlink(prefix+report, filepath.Join(results, "TEST-"+name+".xml")); err != nil {
				t.Skip(err)
			}
		}
		for _, dir := range []string{filepath.Clean(checkout), checkout, checkout + "//", base + "//.///project"} {
			cmd, err := gradle.Resolve(dir, "", "./gradlew")
			if err != nil {
				t.Fatal(err)
			}
			cmd.Args = []string{":app:test"}
			checkJUnitCheckoutReports(t, cmd, len(prefixes), 0)
		}
	})
	for _, name := range []string{"project", "alias"} {
		t.Run(name, func(t *testing.T) {
			base := t.TempDir()
			project := filepath.Join(base, "project")
			step := filepath.Join(base, "step")
			if err := os.Mkdir(step, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(project, filepath.Join(base, "alias")); err != nil {
				t.Skip(err)
			}
			writeGeneratedFile(t, filepath.Join(project, "gradlew"), "#!/bin/sh\n")
			results := filepath.Join(project, "app/build/test-results/test")
			if err := os.MkdirAll(results, 0700); err != nil {
				t.Fatal(err)
			}
			suffix := "/../" + name + "/app/.."
			original := step + suffix
			for label, dir := range map[string]string{"Original": original, "Clean": filepath.Clean(original)} {
				report := "/reports/" + label + ".xml"
				writeGeneratedFile(t, project+report, `<testsuite><testcase name="`+label+`"/></testsuite>`)
				if err := os.Symlink(dir+report, filepath.Join(results, "TEST-"+label+".xml")); err != nil {
					t.Fatal(err)
				}
			}
			cmd, err := gradle.Resolve(base+"/./step"+suffix, "", "./gradlew")
			if err != nil {
				t.Fatal(err)
			}
			cmd.Args = []string{":app:test"}
			checkJUnitCheckoutReports(t, cmd, 2, 0)
			if err := os.Remove(step); err != nil {
				t.Fatal(err)
			}
			other := t.TempDir()
			if err := os.Mkdir(filepath.Join(other, "step"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(other, name, "app"), 0700); err != nil {
				t.Fatal(err)
			}
			writeGeneratedFile(t, filepath.Join(other, name, "reports/Original.xml"), "<testsuite/>")
			if err := os.Symlink(filepath.Join(other, "step"), step); err != nil {
				t.Fatal(err)
			}
			checkJUnitCheckoutReports(t, cmd, 1, 1)
		})
	}
}

func testCheckoutAliasAfterParentStep(t *testing.T, nested bool) {
	project, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	base := project
	if !nested {
		base = t.TempDir()
	}
	alias := filepath.Join(base, "checkout")
	if err := os.Symlink(project, alias); err != nil {
		t.Skip(err)
	}
	writeGeneratedFile(t, filepath.Join(project, "gradlew"), "#!/bin/sh\n")
	writeGeneratedFile(t, filepath.Join(project, "app/build/test-results/test/TEST-Local.xml"),
		`<testsuite><testcase name="passes" classname="example.Local"/></testsuite>`)
	writeGeneratedFile(t, filepath.Join(project, "reports/result.xml"),
		`<testsuite><testcase name="linked" classname="example.Linked"/></testsuite>`)
	if err := os.Symlink(filepath.Join(alias, "reports/result.xml"), filepath.Join(project, "app/build/test-results/test/TEST-Linked.xml")); err != nil {
		t.Fatal(err)
	}
	cmd, err := gradle.Resolve(alias+"/app/..", "", "./gradlew")
	if err != nil {
		t.Fatal(err)
	}
	cmd.Args = []string{":app:test"}
	checkJUnitCheckoutReports(t, cmd, 2, 0)
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), alias); err != nil {
		t.Fatal(err)
	}
	checkJUnitCheckoutReports(t, cmd, 1, 1)
}

func checkJUnitCheckoutReports(t *testing.T, cmd gradle.Command, count, errors int) {
	t.Helper()
	result := runner.Result{
		StartTime:  time.Now().Add(-time.Minute),
		RawLogPath: writeTestLog(t, []string{"> Task :app:test", "BUILD SUCCESSFUL in 1s"}),
	}
	summary, err := Reduce(cmd, result)
	if err != nil {
		t.Fatal(err)
	}
	if scan := summary.JUnitScan; scan == nil || scan.Parsed != count || scan.ErrorCount != errors || summary.PassedTestCount != count {
		t.Fatalf("expected %d tests and %d scan errors, got %d tests and %+v", count, errors, summary.PassedTestCount, scan)
	}
}
