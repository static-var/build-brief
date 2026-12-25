package reducer

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"
)

func TestDirectJUnitTaskDirsLexicalOrderMatchesWalkDir(t *testing.T) {
	dirs, ok := directJUnitTaskDirs([]string{":app-extra:test", ":app:test", ":app:unit:test"}, nil)
	if !ok {
		t.Fatalf("expected direct task dirs to succeed")
	}
	// Segment-wise order: "app" < "app-extra" (even though '-' < '/' as bytes).
	want := []string{
		"app/build/test-results/test",
		"app/unit/build/test-results/test",
		"app-extra/build/test-results/test",
	}
	if !reflect.DeepEqual(dirs, want) {
		t.Fatalf("got %v, want %v", dirs, want)
	}
}

func TestDirectJUnitTaskDirsSkipsSymlinkedDirectoryAndSurfacesBrokenReportLink(t *testing.T) {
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

func TestWalkJUnitTestResultsDirsPreservesLexicalOrderAcrossParallelWorkers(t *testing.T) {
	project := t.TempDir()
	mods := []string{"m05", "m01", "m04", "m02", "m03", "m06", "m00"}
	for _, m := range mods {
		writeGeneratedFile(t, filepath.Join(project, m, "build", "test-results", "test", "TEST-A.xml"), "<testsuite/>")
		writeGeneratedFile(t, filepath.Join(project, m, "build", "intermediates", "a.class"), "x")
		writeGeneratedFile(t, filepath.Join(project, m, "src", "main", "A.java"), "class A{}")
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
	want := []string{
		"m00/build/test-results",
		"m01/build/test-results",
		"m02/build/test-results",
		"m03/build/test-results",
		"m04/build/test-results",
		"m05/build/test-results",
		"m06/build/test-results",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
