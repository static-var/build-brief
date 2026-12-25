package reducer

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"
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
}
