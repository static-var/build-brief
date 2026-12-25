package reducer

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"build-brief/internal/gradle"
	"build-brief/internal/runner"
)

func TestJUnitReportsDoNotShareCaseState(t *testing.T) {
	project := t.TempDir()
	dir := filepath.Join(project, "build", "test-results", "test")
	start := time.Now()
	for index, report := range []string{
		`<testsuite>
              <testcase><skipped/></testcase>
              <testcase name="a" classname="First"><failure message="failed"/></testcase>
          </testsuite>`,
		`<testsuite><testcase/><testcase><output><failure/></output></testcase></testsuite>`,
		`<testsuite><testcase name="broken"><error message="partial"><invalid></testcase></testsuite>`,
		`<testsuite xmlns:x="urn:junit">
              <testcase/>
              <x:testcase name="b" classname="Last"><skipped/><x:error message="a &amp; b"/></x:testcase>
          </testsuite>`,
	} {
		writeGeneratedFile(t, filepath.Join(dir, fmt.Sprintf("TEST-%d.xml", index)), report)
	}
	command := gradle.Command{ProjectDir: project, Executable: "./gradlew", Args: []string{"test"}}
	summary, err := Reduce(command, runner.Result{
		StartTime:  start,
		RawLogPath: writeTestLog(t, []string{"> Task :test", "BUILD SUCCESSFUL in 1s"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if scan := summary.JUnitScan; scan == nil || scan.Parsed != 3 || scan.ErrorCount != 1 || scan.SkippedTests != 1 {
		t.Fatalf("unexpected report counts: %+v", scan)
	}
	if summary.PassedTestCount != 3 || summary.FailedTestCount != 2 || strings.Join(summary.FailedTests, ",") != "First > a,Last > b" {
		t.Fatalf("got %d passed and %d failed: %v", summary.PassedTestCount, summary.FailedTestCount, summary.FailedTests)
	}
	if !contains(summary.ImportantLines, "Last > b: a & b") {
		t.Fatalf("missing decoded error: %v", summary.ImportantLines)
	}
}

func BenchmarkJUnitReportParsing(b *testing.B) {
	const files, tests = 16, 500
	project := b.TempDir()
	dir := filepath.Join(project, "build", "test-results", "test")
	if err := os.MkdirAll(dir, 0755); err != nil {
		b.Fatal(err)
	}
	report := []byte("<testsuite>" + strings.Repeat(`<testcase classname="example.Test" name="passes()" time="0.001"/>`, tests) + "</testsuite>")
	start := time.Now()
	for i := 0; i < files; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("TEST-%d.xml", i)), report, 0600); err != nil {
			b.Fatal(err)
		}
	}
	invocation := analyzeSemanticInvocation([]string{"test"})
	invocation.observeTask("> Task :test")
	b.SetBytes(int64(files * len(report)))
	b.ReportAllocs()
	for b.Loop() {
		summary := Summary{Success: true}
		failed := newBoundedStringCollector(maxFailedTests, maxSummaryCollectionBytes, true)
		important := newBoundedStringCollector(maxImportantLines, maxSummaryCollectionBytes, true)
		warnings := newBoundedStringCollector(maxWarnings, maxSummaryCollectionBytes, true)
		enrichWithJUnitResults(gradle.Command{ProjectDir: project}, runner.Result{StartTime: start}, invocation, &summary, failed, important, warnings)
		if summary.PassedTestCount != files*tests || summary.JUnitScan == nil || summary.JUnitScan.Parsed != files {
			b.Fatalf("unexpected reports: %+v, %d passed", summary.JUnitScan, summary.PassedTestCount)
		}
	}
}
