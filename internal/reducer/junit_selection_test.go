package reducer

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestJUnitSelectionPrefersLateFreshReportOverCachedSiblings(t *testing.T) {
	project := t.TempDir()
	invocation := analyzeSemanticInvocation([]string{"test"})
	invocation.observeTask("> Task :app:test UP-TO-DATE")
	invocation.observeTask("> Task :app:integrationTest")
	invocation.observeTask("> Task :service:test")
	for _, task := range []string{"test", "integrationTest"} {
		for _, name := range []string{"TEST-A.xml", "TEST-B.xml"} {
			writeGeneratedFile(t, filepath.Join(project, "app", "build", "test-results", task, name), "<testsuite/>")
		}
	}
	start := time.Now().Add(2 * junitTimeSkew)
	cached := selectJUnitReportFiles(project, start, true, invocation)
	expectedDir := filepath.Join(project, "app", "build", "test-results", "test")
	if !cached.reused || cached.discovered != 2 || len(cached.files) != 2 || cached.errorCount != 0 ||
		cached.files[0] != filepath.Join(expectedDir, "TEST-A.xml") || cached.files[1] != filepath.Join(expectedDir, "TEST-B.xml") {
		t.Fatalf("expected two reports for the cached app:test task, got %+v", cached)
	}
	fresh := filepath.Join(project, "service", "build", "test-results", "test", "TEST-current.xml")
	writeGeneratedFile(t, fresh, "<testsuite/>")
	if err := os.Chtimes(fresh, start, start); err != nil {
		t.Fatal(err)
	}
	current := selectJUnitReportFiles(project, start, true, invocation)
	if current.reused || current.mixed || current.discovered != 1 || len(current.files) != 1 || current.files[0] != fresh {
		t.Fatalf("expected only the fresh service report, got %+v", current)
	}
}

func BenchmarkSelectCachedJUnitReports(b *testing.B) {
	project := b.TempDir()
	invocation := analyzeSemanticInvocation([]string{"test"})
	const modules = 48
	for i := 0; i < modules; i++ {
		module := fmt.Sprintf("module%03d", i)
		dir := filepath.Join(project, "feature", module, "build", "test-results", "test")
		if err := os.MkdirAll(dir, 0755); err != nil {
			b.Fatal(err)
		}
		for j := 0; j < 2; j++ {
			path := filepath.Join(dir, fmt.Sprintf("TEST-%d.xml", j))
			if err := os.WriteFile(path, []byte("<testsuite/>"), 0600); err != nil {
				b.Fatal(err)
			}
		}
		invocation.observeTask("> Task :feature:" + module + ":test UP-TO-DATE")
	}
	start := time.Now().Add(2 * junitTimeSkew)
	b.ReportAllocs()
	for b.Loop() {
		selection := selectJUnitReportFiles(project, start, true, invocation)
		if !selection.reused || selection.discovered != modules*2 || selection.errorCount != 0 {
			b.Fatalf("unexpected cached reports: %+v", selection)
		}
	}
}
