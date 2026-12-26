package reducer

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"build-brief/internal/gradle"
	"build-brief/internal/runner"
)

func TestSelectJUnitReportFilesRejectsTraversalSelectors(t *testing.T) {
	outer := t.TempDir()
	project := filepath.Join(outer, "project")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	writeGeneratedFile(t, filepath.Join(outer, "outside", "build", "test-results", "test", "TEST-Secret.xml"), "<testsuite/>")

	invocation := analyzeSemanticInvocation([]string{"test"})
	invocation.observeTask(`> Task :..\outside:test`)
	invocation.observeTask(`> Task :../outside:test`)

	sel := selectJUnitReportFiles(project, time.Now().Add(-time.Minute), false, invocation)
	if len(sel.files) != 0 {
		t.Fatalf("expected traversal selector not to escape projectDir, got %+v", sel)
	}
}

func TestSelectJUnitReportFilesNestedBuildProject(t *testing.T) {
	project := t.TempDir()
	nestedRoot := filepath.Join(project, "build", "build", "test-results", "test", "TEST-Nested.xml")
	nestedFeature := filepath.Join(project, "build", "feature", "build", "test-results", "test", "TEST-Feature.xml")
	writeGeneratedFile(t, nestedRoot, "<testsuite/>")
	writeGeneratedFile(t, nestedFeature, "<testsuite/>")

	invocation := analyzeSemanticInvocation([]string{":build:test", ":build:feature:test"})
	invocation.observeTask("> Task :build:test")
	invocation.observeTask("> Task :build:feature:test")

	sel := selectJUnitReportFiles(project, time.Now().Add(-time.Minute), false, invocation)
	want := []string{nestedRoot, nestedFeature}
	if !reflect.DeepEqual(sel.files, want) {
		t.Fatalf("expected nested :build:* reports %v, got %+v", want, sel.files)
	}

	withoutEvents := analyzeSemanticInvocation([]string{":build:feature:test"})
	fresh := selectJUnitReportFiles(project, time.Now().Add(-time.Minute), false, withoutEvents)
	if !reflect.DeepEqual(fresh.files, want) {
		t.Errorf("unscoped fresh reports = %v, want %v", fresh.files, want)
	}
	cached := selectJUnitReportFiles(project, time.Time{}, true, analyzeSemanticInvocation([]string{"test"}))
	if !cached.reused || !reflect.DeepEqual(cached.files, want) {
		t.Errorf("unqualified cached test = %+v, want %v", cached, want)
	}
}

func TestSelectJUnitReportFilesCheckoutNamedSkippedDir(t *testing.T) {
	parent := t.TempDir()
	project := filepath.Join(parent, "buildSrc")
	report := filepath.Join(project, "app", "build", "test-results", "test", "TEST-A.xml")
	writeGeneratedFile(t, report, "<testsuite/>")

	invocation := analyzeSemanticInvocation([]string{"test"})
	invocation.observeTask("> Task :app:test")

	sel := selectJUnitReportFiles(project, time.Now().Add(-time.Minute), false, invocation)
	if len(sel.files) != 1 || sel.files[0] != report {
		t.Fatalf("expected report %q inside checkout named buildSrc, got %+v", report, sel)
	}
	nested := filepath.Join(project, "build", "feature", "build", "test-results", "test", "TEST-B.xml")
	writeGeneratedFile(t, nested, "<testsuite/>")
	invocation.observeTask("> Task :build:feature:test")
	sel = selectJUnitReportFiles(project, time.Now().Add(-time.Minute), false, invocation)
	if !reflect.DeepEqual(sel.files, []string{report, nested}) {
		t.Fatalf("full scan skipped checkout named buildSrc: %+v", sel)
	}
}

func TestSelectJUnitReportFilesCheckoutNamedBuild(t *testing.T) {
	parent := t.TempDir()
	project := filepath.Join(parent, "build")
	report := filepath.Join(project, "build", "test-results", "test", "TEST-A.xml")
	writeGeneratedFile(t, report, "<testsuite/>")

	invocation := analyzeSemanticInvocation([]string{"test"})
	sel := selectJUnitReportFiles(project, time.Now().Add(-time.Minute), false, invocation)
	if len(sel.files) != 1 || sel.files[0] != report {
		t.Fatalf("expected report %q inside checkout named build, got %+v", report, sel)
	}
}

func TestSelectJUnitReportFilesRootSymlinkAndRegularFileAncestor(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires elevated privileges on Windows")
	}
	realRoot := t.TempDir()
	writeGeneratedFile(t, filepath.Join(realRoot, "app", "build", "test-results", "test", "TEST-A.xml"), "<testsuite/>")
	symlinkRoot := filepath.Join(t.TempDir(), "project-link")
	if err := os.Symlink(realRoot, symlinkRoot); err != nil {
		t.Fatal(err)
	}

	invocation := analyzeSemanticInvocation([]string{"test"})
	invocation.observeTask("> Task :app:test")

	sel := selectJUnitReportFiles(symlinkRoot, time.Now().Add(-time.Minute), false, invocation)
	if len(sel.files) != 0 || sel.errorCount != 0 {
		t.Fatalf("expected symlinked project root to be skipped cleanly, got %+v", sel)
	}

	// Regular file at app/build must be skipped without recording ENOTDIR.
	proj2 := t.TempDir()
	writeGeneratedFile(t, filepath.Join(proj2, "app", "build"), "not a directory")
	sel2 := selectJUnitReportFiles(proj2, time.Now().Add(-time.Minute), false, invocation)
	if len(sel2.files) != 0 || sel2.errorCount != 0 {
		t.Fatalf("expected regular file ancestor to produce no scan errors, got %+v", sel2)
	}
}

func TestSelectJUnitReportFilesExactCaseOnCaseInsensitiveFS(t *testing.T) {
	project := t.TempDir()
	writeGeneratedFile(t, filepath.Join(project, "App", "build", "test-results", "test", "TEST-A.xml"), "<testsuite/>")

	invocation := analyzeSemanticInvocation([]string{"test"})
	invocation.observeTask("> Task :app:test")

	sel := selectJUnitReportFiles(project, time.Now().Add(-time.Minute), false, invocation)
	if len(sel.files) != 0 {
		t.Fatalf("expected :app:test not to match on-disk App directory, got %+v", sel)
	}
}

func TestSelectJUnitReportFilesSkipsSymlinkedDirectoryAndSurfacesBrokenReportLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires elevated privileges on Windows")
	}
	project := t.TempDir()
	outside := t.TempDir()
	writeGeneratedFile(t, filepath.Join(outside, "build", "test-results", "test", "TEST-Outside.xml"), "<testsuite/>")
	if err := os.Symlink(outside, filepath.Join(project, "linked")); err != nil {
		t.Fatal(err)
	}
	realDir := filepath.Join(project, "real", "build", "test-results", "test")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "missing.xml"), filepath.Join(realDir, "TEST-Broken.xml")); err != nil {
		t.Fatal(err)
	}

	invocation := analyzeSemanticInvocation([]string{"test"})
	invocation.observeTask("> Task :linked:test")
	invocation.observeTask("> Task :real:test")

	sel := selectJUnitReportFiles(project, time.Now().Add(-time.Minute), false, invocation)
	if len(sel.files) != 0 {
		t.Fatalf("expected symlinked project dir to be skipped, got files=%v", sel.files)
	}
	if sel.errorCount != 1 {
		t.Fatalf("expected broken report symlink error to be surfaced, got errorCount=%d errors=%v", sel.errorCount, sel.errors)
	}
}

func TestWalkJUnitTestResultsDirsPreservesLexicalOrderAndStopsEarly(t *testing.T) {
	project := t.TempDir()
	for i := 0; i < 12; i++ {
		mod := fmt.Sprintf("m%02d", (i*7)%12)
		writeGeneratedFile(t, filepath.Join(project, mod, "build", "test-results", "test", "TEST-A.xml"), "<testsuite/>")
		writeGeneratedFile(t, filepath.Join(project, mod, "build", "intermediates", "a.class"), "x")
		writeGeneratedFile(t, filepath.Join(project, mod, "src", "main", "A.java"), "class A{}")
	}
	var got []string
	walkJUnitTestResultsDirs(project, func(p string, err error) bool {
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		rel, err := filepath.Rel(project, p)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, filepath.ToSlash(rel))
		return true
	})
	want := make([]string, 12)
	for i := range want {
		want[i] = fmt.Sprintf("m%02d/build/test-results", i)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}

	// Stopping after 2 results must stop invoking visit immediately.
	var partial []string
	walkJUnitTestResultsDirs(project, func(p string, err error) bool {
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		partial = append(partial, p)
		return len(partial) < 2
	})
	if len(partial) != 2 {
		t.Fatalf("expected early stop at 2 visits, got %d", len(partial))
	}
}

func TestUnscopedJUnitWalkIgnoresCheckoutAncestors(t *testing.T) {
	project := filepath.Join(t.TempDir(), "build", "test-results", "checkout")
	writeGeneratedFile(t, filepath.Join(project, "src", "TEST-fixture.xml"), "<testsuite/>")
	real := filepath.Join(project, "build", "test-results", "test", "TEST-Actual.xml")
	writeGeneratedFile(t, real, "<testsuite/>")
	got := selectJUnitReportFiles(project, time.Now().Add(-time.Minute), false, semanticInvocation{})
	if !reflect.DeepEqual(got.files, []string{real}) {
		t.Fatalf("reports = %v, want only %s", got.files, real)
	}
}

func TestUnscopedJUnitWalkThroughSearchableBuild(t *testing.T) {
	project := t.TempDir()
	build := filepath.Join(project, "app", "build")
	report := filepath.Join(build, "test-results", "test", "TEST-Readable.xml")
	writeGeneratedFile(t, report, "<testsuite/>")
	if err := os.Chmod(build, 0111); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = os.Chmod(build, 0755) })
	if _, err := os.ReadDir(build); err == nil {
		t.Skip("directory is still listable")
	}
	got := selectJUnitReportFiles(project, time.Now().Add(-time.Minute), false, semanticInvocation{})
	if !reflect.DeepEqual(got.files, []string{report}) || got.errorCount != 0 {
		t.Fatalf("expected readable reports inside searchable build directory, got %+v", got)
	}
	wantRel := filepath.Join("test", "TEST-Readable.xml")
	if got.rootedFiles[report].rel != wantRel || got.rootedFiles[report].root == nil {
		t.Fatalf("expected rooted fallback path %q, got %+v", wantRel, got.rootedFiles[report])
	}
}

func TestUnscopedJUnitWalkPreservesErrorOnNestedBuildInTestResults(t *testing.T) {
	project := t.TempDir()
	nestedBuild := filepath.Join(project, "app", "build", "test-results", "test", "build")
	writeGeneratedFile(t, filepath.Join(nestedBuild, "TEST-Hidden.xml"), "<testsuite/>")
	if err := os.Chmod(nestedBuild, 0111); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = os.Chmod(nestedBuild, 0755) })
	if _, err := os.ReadDir(nestedBuild); err == nil {
		t.Skip("directory is still listable")
	}
	got := selectJUnitReportFiles(project, time.Now().Add(-time.Minute), false, semanticInvocation{})
	if got.errorCount != 1 || len(got.errors) != 1 || !strings.Contains(got.errors[0], "app/build/test-results/test/build") {
		t.Fatalf("expected permission error inside test-results to be preserved, got %+v", got)
	}
}

func TestPermissionFallbackConfinesDiscoveryAndReadsToCheckout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod 0111 and unprivileged symlinks are Unix-specific")
	}

	t.Run("swapped build symlink outside checkout is rejected", func(t *testing.T) {
		project := t.TempDir()
		outside := t.TempDir()
		writeGeneratedFile(t, filepath.Join(outside, "test-results", "test", "TEST-Outside.xml"), `<testsuite><testcase name="secret" classname="OutsideTest"/></testsuite>`)
		if err := os.MkdirAll(filepath.Join(project, "app"), 0o755); err != nil {
			t.Fatal(err)
		}
		buildLink := filepath.Join(project, "app", "build")
		if err := os.Symlink(outside, buildLink); err != nil {
			t.Fatal(err)
		}

		root := &checkoutRoot{}
		defer root.close()
		sel := junitReportSelection{files: make([]string, 0, maxJUnitReportFiles)}
		root.project = openTestProject(t, project)
		w := junitWalk{projectDir: project, threshold: time.Now().Add(-time.Minute), freshOnly: true, selection: &sel, roots: root}
		w.results(buildLink)
		if len(sel.files) != 0 {
			t.Fatalf("expected symlinked build dir outside checkout to yield no files, got %+v", sel)
		}
	})

	t.Run("searchable build parses in-checkout report and blocks escaping symlinks", func(t *testing.T) {
		project := t.TempDir()
		outside := t.TempDir()
		secretFile := filepath.Join(outside, "TEST-Secret.xml")
		writeGeneratedFile(t, secretFile, `<testsuite><testcase name="secret" classname="OutsideTest"/></testsuite>`)

		build := filepath.Join(project, "app", "build")
		reportDir := filepath.Join(build, "test-results", "test")
		insideFile := filepath.Join(reportDir, "TEST-Inside.xml")
		writeGeneratedFile(t, insideFile, `<testsuite><testcase name="ok" classname="InsideTest"/></testsuite>`)
		if err := os.Symlink(secretFile, filepath.Join(reportDir, "TEST-Escape.xml")); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(build, 0111); err != nil {
			t.Skip(err)
		}
		t.Cleanup(func() { _ = os.Chmod(build, 0755) })
		if _, err := os.ReadDir(build); err == nil {
			t.Skip("directory is still listable")
		}

		summary, err := Reduce(gradle.Command{Args: []string{"test"}, ProjectDir: project}, runner.Result{
			ExitCode:   0,
			StartTime:  time.Now().Add(-time.Minute),
			RawLogPath: writeTestLog(t, []string{"BUILD SUCCESSFUL"}),
		})
		if err != nil {
			t.Fatalf("Reduce failed: %v", err)
		}
		if summary.PassedTestCount != 1 || summary.JUnitScan == nil || summary.JUnitScan.Parsed != 1 {
			t.Fatalf("expected only in-checkout report to be parsed, got summary=%+v scan=%+v", summary, summary.JUnitScan)
		}
		if summary.JUnitScan.ErrorCount != 1 {
			t.Fatalf("expected escaping report symlink to record 1 error, got %+v", summary.JUnitScan)
		}
	})

	t.Run("searchable build blocks test-results symlink outside checkout", func(t *testing.T) {
		project := t.TempDir()
		outside := t.TempDir()
		writeGeneratedFile(t, filepath.Join(outside, "test", "TEST-Outside.xml"), `<testsuite><testcase name="secret" classname="OutsideTest"/></testsuite>`)

		build := filepath.Join(project, "app", "build")
		if err := os.MkdirAll(build, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(build, "test-results")); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(build, 0111); err != nil {
			t.Skip(err)
		}
		t.Cleanup(func() { _ = os.Chmod(build, 0755) })
		if _, err := os.ReadDir(build); err == nil {
			t.Skip("directory is still listable")
		}

		summary, err := Reduce(gradle.Command{Args: []string{"test"}, ProjectDir: project}, runner.Result{
			ExitCode:   0,
			StartTime:  time.Now().Add(-time.Minute),
			RawLogPath: writeTestLog(t, []string{"BUILD SUCCESSFUL"}),
		})
		if err != nil {
			t.Fatalf("Reduce failed: %v", err)
		}
		if summary.PassedTestCount != 0 || (summary.JUnitScan != nil && summary.JUnitScan.Parsed != 0) {
			t.Fatalf("expected symlinked test-results outside checkout not to be parsed, got %+v", summary)
		}
	})

	t.Run("reused report under searchable build is opened through checkout root", func(t *testing.T) {
		project := t.TempDir()
		build := filepath.Join(project, "app", "build")
		report := filepath.Join(build, "test-results", "test", "TEST-Cached.xml")
		writeGeneratedFile(t, report, `<testsuite><testcase name="cached" classname="CachedTest"/></testsuite>`)
		old := time.Now().Add(-time.Hour)
		if err := os.Chtimes(report, old, old); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(build, 0111); err != nil {
			t.Skip(err)
		}
		t.Cleanup(func() { _ = os.Chmod(build, 0755) })
		if _, err := os.ReadDir(build); err == nil {
			t.Skip("directory is still listable")
		}

		sel := selectJUnitReportFiles(project, time.Now(), true, analyzeSemanticInvocation([]string{"test"}))
		if !sel.reused || len(sel.files) != 1 || sel.files[0] != report || sel.rootedFiles[report].root == nil {
			t.Fatalf("expected reused rooted selection for cached report, got %+v", sel)
		}
		summary, err := Reduce(gradle.Command{Args: []string{"test"}, ProjectDir: project}, runner.Result{
			ExitCode:   0,
			StartTime:  time.Now(),
			RawLogPath: writeTestLog(t, []string{"BUILD SUCCESSFUL"}),
		})
		if err != nil {
			t.Fatalf("Reduce failed: %v", err)
		}
		if summary.PassedTestCount != 1 || summary.JUnitScan == nil || summary.JUnitScan.ResultsSource != "reused" {
			t.Fatalf("expected reused report under searchable build to parse, got summary=%+v scan=%+v", summary, summary.JUnitScan)
		}
	})
}

func TestKeepOnlySelectedJUnitRoots(t *testing.T) {
	project := t.TempDir()
	roots := &checkoutRoot{}
	defer roots.close()
	var selection junitReportSelection
	roots.project = openTestProject(t, project)
	w := junitWalk{projectDir: project, selection: &selection, roots: roots}
	for i := range 12 {
		build := filepath.Join(project, fmt.Sprint(i), "build")
		dir := filepath.Join(build, "test-results", "test")
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if i == 3 {
			writeGeneratedFile(t, filepath.Join(dir, "TEST-Selected.xml"), "<testsuite/>")
		}
		w.results(build)
	}
	if len(roots.roots) != 1 || len(selection.files) != 1 {
		t.Fatalf("kept %d roots for %d reports, want one of each", len(roots.roots), len(selection.files))
	}
}

func openTestProject(t *testing.T, project string) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(project)
	if err != nil {
		t.Fatal(err)
	}
	return root
}
