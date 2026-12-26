package reducer

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"build-brief/internal/artifacts"
	"build-brief/internal/gradle"
	"build-brief/internal/runner"
)

func TestReduceFailureSummary(t *testing.T) {
	command := gradle.Command{
		Executable: "/tmp/gradlew",
		Args:       []string{"--console=plain", "test"},
		ProjectDir: "/tmp/project",
		Source:     gradle.SourceWrapper,
	}
	result := runner.Result{
		ExitCode: 1,
		Duration: 3*time.Second + 250*time.Millisecond,
		RawLogPath: writeTestLog(t, []string{
			"> Task :app:test FAILED",
			"ExampleTest > works FAILED",
			"warning: unstable API usage",
			"Deprecated Gradle features were used in this build, making it incompatible with Gradle 9.0.",
			"FAILURE: Build failed with an exception.",
			"* What went wrong:",
			"Execution failed for task ':app:test'.",
			"BUILD FAILED in 3s",
		}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce failure log: %v", err)
	}

	if summary.Success {
		t.Fatal("expected failed summary")
	}
	if summary.BuildStatusLine != "BUILD FAILED in 3s" {
		t.Fatalf("unexpected build status line: %q", summary.BuildStatusLine)
	}
	if summary.SchemaVersion != "v1" {
		t.Fatalf("unexpected schema version: %q", summary.SchemaVersion)
	}
	if summary.WarningCount != 2 {
		t.Fatalf("expected 2 warnings, got %d", summary.WarningCount)
	}
	if len(summary.FailedTasks) != 1 || summary.FailedTasks[0] != ":app:test" {
		t.Fatalf("unexpected failed tasks: %v", summary.FailedTasks)
	}
	if len(summary.FailedTests) != 1 || summary.FailedTests[0] != "ExampleTest > works" {
		t.Fatalf("unexpected failed tests: %v", summary.FailedTests)
	}
	if len(summary.ImportantLines) == 0 {
		t.Fatal("expected important lines")
	}
}

func TestReduceSuccessSummary(t *testing.T) {
	command := gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"--console=plain", "build"},
		ProjectDir: t.TempDir(),
		Source:     gradle.SourceSystem,
	}
	startTime := time.Now()
	reportDir := filepath.Join(command.ProjectDir, "app", "build", "test-results", "test")
	if err := os.MkdirAll(reportDir, 0o755); err != nil {
		t.Fatalf("mkdir report dir: %v", err)
	}
	report := `<?xml version="1.0" encoding="UTF-8"?>
<testsuite name="example.SampleTest" tests="3" skipped="1" failures="1" errors="0">
  <testcase name="passesOne" classname="example.SampleTest"></testcase>
  <testcase name="passesTwo" classname="example.SampleTest"></testcase>
  <testcase name="fails" classname="example.SampleTest"><failure message="boom" type="AssertionError">boom</failure></testcase>
  <testcase name="skipped" classname="example.SampleTest"><skipped/></testcase>
</testsuite>`
	if err := os.WriteFile(filepath.Join(reportDir, "TEST-example.SampleTest.xml"), []byte(report), 0o644); err != nil {
		t.Fatalf("write junit report: %v", err)
	}
	result := runner.Result{
		ExitCode:  0,
		Duration:  5 * time.Second,
		StartTime: startTime,
		RawLogPath: writeTestLog(t, []string{
			"> Task :compileKotlin",
			"> Task :app:test",
			"BUILD SUCCESSFUL in 5s",
		}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce success log: %v", err)
	}

	if !summary.Success {
		t.Fatal("expected successful summary")
	}
	if summary.BuildStatusLine != "BUILD SUCCESSFUL in 5s" {
		t.Fatalf("unexpected build status line: %q", summary.BuildStatusLine)
	}
	if summary.WarningCount != 0 {
		t.Fatalf("expected 0 warnings, got %d", summary.WarningCount)
	}
	if summary.Duration != "5s" {
		t.Fatalf("unexpected duration: %s", summary.Duration)
	}
	if summary.PassedTestCount != 2 || summary.FailedTestCount != 1 {
		t.Fatalf("expected junit counts 2 passed / 1 failed, got %d passed / %d failed", summary.PassedTestCount, summary.FailedTestCount)
	}
	if summary.JUnitScan == nil || summary.JUnitScan.Discovered != 1 || summary.JUnitScan.Parsed != 1 || summary.JUnitScan.Skipped != 0 || summary.JUnitScan.SkippedTests != 1 || summary.JUnitScan.Truncated {
		t.Fatalf("unexpected complete junit scan metadata: %+v", summary.JUnitScan)
	}
	if summary.FailedTasks == nil || summary.FailedTests == nil || summary.Warnings == nil || summary.ImportantLines == nil {
		t.Fatal("expected summary slices to be initialized")
	}
	if summary.Artifacts == nil {
		t.Fatal("expected artifacts slice to be initialized")
	}
}

func TestReduceCapturesDevelocityBuildScanURL(t *testing.T) {
	command := gradle.Command{
		Executable: "/tmp/gradlew",
		Args:       []string{"--console=plain", "build"},
		ProjectDir: "/tmp/project",
		Source:     gradle.SourceWrapper,
	}
	result := runner.Result{
		ExitCode: 0,
		Duration: time.Second,
		RawLogPath: writeTestLog(t, []string{
			"> Task :build",
			"Publishing Build Scan to Develocity...",
			"https://develocity.internal.example/s/abc123",
			"BUILD SUCCESSFUL in 1s",
		}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce build scan log: %v", err)
	}

	if len(summary.BuildScanURLs) != 1 || summary.BuildScanURLs[0] != "https://develocity.internal.example/s/abc123" {
		t.Fatalf("expected Develocity build scan URL, got %v", summary.BuildScanURLs)
	}
}

func TestReduceCapturesSameLineBuildScanURL(t *testing.T) {
	command := gradle.Command{
		Executable: "/tmp/gradlew",
		Args:       []string{"--console=plain", "build"},
		ProjectDir: "/tmp/project",
		Source:     gradle.SourceWrapper,
	}
	result := runner.Result{
		ExitCode: 0,
		Duration: time.Second,
		RawLogPath: writeTestLog(t, []string{
			"Build scan: https://develocity.internal.example/s/same-line.",
			"BUILD SUCCESSFUL in 1s",
		}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce same-line build scan log: %v", err)
	}

	if len(summary.BuildScanURLs) != 1 || summary.BuildScanURLs[0] != "https://develocity.internal.example/s/same-line" {
		t.Fatalf("expected same-line build scan URL without trailing punctuation, got %v", summary.BuildScanURLs)
	}
}

func TestReduceStreamsPastUnrelatedURLsToLateBuildScanURL(t *testing.T) {
	urls := make([]string, 0, maxBuildScanURLs+2)
	for i := 0; i < maxBuildScanURLs+1; i++ {
		urls = append(urls, fmt.Sprintf("https://example.invalid/unrelated/%d", i))
	}
	urls = append(urls, "https://develocity.internal.example/s/late-scan")

	summary, err := Reduce(gradle.Command{
		Executable: "/tmp/gradlew",
		Args:       []string{"--console=plain", "build"},
		ProjectDir: t.TempDir(),
		Source:     gradle.SourceWrapper,
	}, runner.Result{
		ExitCode: 0,
		Duration: time.Second,
		RawLogPath: writeTestLog(t, []string{
			"Build scan: " + strings.Join(urls, " "),
			"BUILD SUCCESSFUL in 1s",
		}),
	})
	if err != nil {
		t.Fatalf("reduce late build scan URL: %v", err)
	}
	if len(summary.BuildScanURLs) != 1 || summary.BuildScanURLs[0] != "https://develocity.internal.example/s/late-scan" {
		t.Fatalf("build scan URLs = %v, want late scan URL", summary.BuildScanURLs)
	}
	if summary.Reducer != nil {
		if _, ok := summary.Reducer.Collections["build_scan_urls"]; ok {
			t.Fatalf("unrelated URLs must not make build-scan metadata partial: %+v", summary.Reducer)
		}
	}
}

func TestReduceBuildScanCapacityTracksOnlyRealScanURLs(t *testing.T) {
	urls := make([]string, 0, maxBuildScanURLs+2)
	for i := 0; i < maxBuildScanURLs; i++ {
		urls = append(urls, fmt.Sprintf("https://develocity.internal.example/s/%03d", i))
	}
	urls = append(urls, "https://example.invalid/unrelated", "https://develocity.internal.example/s/late")

	summary, err := Reduce(gradle.Command{
		Executable: "/tmp/gradlew",
		Args:       []string{"--console=plain", "build"},
		ProjectDir: t.TempDir(),
		Source:     gradle.SourceWrapper,
	}, runner.Result{
		ExitCode:   0,
		Duration:   time.Second,
		RawLogPath: writeTestLog(t, []string{"Build scan: " + strings.Join(urls, " "), "BUILD SUCCESSFUL in 1s"}),
	})
	if err != nil {
		t.Fatalf("reduce over-cap build scans: %v", err)
	}
	if len(summary.BuildScanURLs) != maxBuildScanURLs {
		t.Fatalf("retained scans = %d, want %d", len(summary.BuildScanURLs), maxBuildScanURLs)
	}
	if summary.Reducer == nil {
		t.Fatal("expected build-scan capacity metadata")
	}
	metadata, ok := summary.Reducer.Collections["build_scan_urls"]
	if !ok || metadata.Observed != maxBuildScanURLs+1 || metadata.Retained != maxBuildScanURLs || metadata.Omitted != 1 || !metadata.Truncated {
		t.Fatalf("unexpected build-scan capacity metadata: %+v", metadata)
	}
}

func TestReduceBuildScanMetadataDeduplicatesOmittedURLsRegardlessOfOrder(t *testing.T) {
	urls := make([]string, 0, maxBuildScanURLs+1)
	for i := 0; i <= maxBuildScanURLs; i++ {
		urls = append(urls, fmt.Sprintf("https://develocity.internal.example/s/%03d", i))
	}

	reverse := make([]string, len(urls))
	for i := range urls {
		reverse[len(urls)-1-i] = urls[i]
	}
	logs := [][]string{
		append(append([]string{}, urls...), urls[len(urls)-1], urls[len(urls)-1]),
		append(append([]string{}, reverse...), reverse[0], reverse[0]),
	}

	for _, urls := range logs {
		summary, err := Reduce(gradle.Command{
			Executable: "/tmp/gradlew",
			Args:       []string{"--console=plain", "build"},
			ProjectDir: t.TempDir(),
			Source:     gradle.SourceWrapper,
		}, runner.Result{
			ExitCode:   0,
			Duration:   time.Second,
			RawLogPath: writeTestLog(t, []string{"Build scan: " + strings.Join(urls, " "), "BUILD SUCCESSFUL in 1s"}),
		})
		if err != nil {
			t.Fatalf("reduce repeated over-cap build scans: %v", err)
		}
		metadata := summary.Reducer.Collections["build_scan_urls"]
		if metadata.Observed != maxBuildScanURLs+1 || metadata.Retained != maxBuildScanURLs || metadata.Omitted != 1 || metadata.CountPrecision != "exact" || !metadata.Truncated {
			t.Fatalf("repeated scan URL must not change distinct metadata: %+v", metadata)
		}
	}
}

func TestReduceBuildScanMetadataUsesStableLowerBoundsAfterAuxiliaryCapacity(t *testing.T) {
	urls := make([]string, 0, 2*maxBuildScanURLs+1)
	for i := 0; i <= 2*maxBuildScanURLs; i++ {
		urls = append(urls, fmt.Sprintf("https://develocity.internal.example/s/%03d", i))
	}

	reverse := make([]string, len(urls))
	for i := range urls {
		reverse[len(urls)-1-i] = urls[i]
	}
	logs := [][]string{
		append(append([]string{}, urls...), urls[len(urls)-1], urls[len(urls)-1]),
		append(append([]string{}, reverse...), reverse[0], reverse[0]),
	}

	for _, urls := range logs {
		summary, err := Reduce(gradle.Command{
			Executable: "/tmp/gradlew",
			Args:       []string{"--console=plain", "build"},
			ProjectDir: t.TempDir(),
			Source:     gradle.SourceWrapper,
		}, runner.Result{
			ExitCode:   0,
			Duration:   time.Second,
			RawLogPath: writeTestLog(t, []string{"Build scan: " + strings.Join(urls, " "), "BUILD SUCCESSFUL in 1s"}),
		})
		if err != nil {
			t.Fatalf("reduce auxiliary-cap build scans: %v", err)
		}
		metadata := summary.Reducer.Collections["build_scan_urls"]
		if metadata.Observed != 2*maxBuildScanURLs+1 || metadata.Retained != maxBuildScanURLs || metadata.Omitted != maxBuildScanURLs+1 || metadata.CountPrecision != "lower_bound" || !metadata.Truncated {
			t.Fatalf("overflowed scan URL metadata must use stable lower bounds: %+v", metadata)
		}
	}
}

func TestReduceDoesNotTreatGradleHelpURLAsBuildScan(t *testing.T) {
	command := gradle.Command{
		Executable: "/tmp/gradlew",
		Args:       []string{"--console=plain", "build"},
		ProjectDir: "/tmp/project",
		Source:     gradle.SourceWrapper,
	}
	result := runner.Result{
		ExitCode: 1,
		Duration: time.Second,
		RawLogPath: writeTestLog(t, []string{
			"* Try:",
			"> Run with --scan to get full insights from a Build Scan (powered by Develocity).",
			"> Get more help at https://help.gradle.org.",
			"BUILD FAILED in 1s",
		}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce gradle help URL log: %v", err)
	}

	if len(summary.BuildScanURLs) != 0 {
		t.Fatalf("did not expect Gradle help URL as build scan, got %v", summary.BuildScanURLs)
	}
}

func TestReduceDoesNotTreatUnrelatedURLsAsBuildScans(t *testing.T) {
	command := gradle.Command{
		Executable: "/tmp/gradlew",
		Args:       []string{"--console=plain", "build"},
		ProjectDir: "/tmp/project",
		Source:     gradle.SourceWrapper,
	}
	result := runner.Result{
		ExitCode: 1,
		Duration: time.Second,
		RawLogPath: writeTestLog(t, []string{
			"Download https://repo.maven.apache.org/maven2/com/example/library.jar",
			"> Android Gradle plugin requires a newer compileSdk. See https://developer.android.com/build/releases/gradle-plugin for details.",
			"BUILD FAILED in 1s",
		}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce unrelated URL log: %v", err)
	}

	if len(summary.BuildScanURLs) != 0 {
		t.Fatalf("did not expect unrelated URLs as build scans, got %v", summary.BuildScanURLs)
	}
}

func TestReduceCapturesCustomRegexMatches(t *testing.T) {
	command := gradle.Command{
		Executable: "/tmp/gradlew",
		Args:       []string{"--console=plain", "connectedCheck"},
		ProjectDir: "/tmp/project",
		Source:     gradle.SourceWrapper,
	}
	result := runner.Result{
		ExitCode: 0,
		Duration: time.Second,
		RawLogPath: writeTestLog(t, []string{
			"Firebase Test Lab results: https://console.firebase.google.com/project/sample/testlab/histories/bh.123",
			"emulator.wtf run: https://app.emulator.wtf/runs/abc123.",
			"Duplicate emulator.wtf run: https://app.emulator.wtf/runs/abc123.",
			"BUILD SUCCESSFUL in 1s",
		}),
	}

	summary, err := ReduceWithOptions(command, result, Options{
		CustomMatches: []CustomMatchRule{
			{Name: "Firebase Test Lab", Pattern: regexp.MustCompile(`https://console\.firebase\.google\.com/[^\s.]+(?:\.[^\s.]+)*`)},
			{Name: "emulator.wtf", Pattern: regexp.MustCompile(`https://app\.emulator\.wtf/[^\s.]+(?:\.[^\s.]+)*`)},
		},
	})
	if err != nil {
		t.Fatalf("reduce custom matches: %v", err)
	}

	if len(summary.CustomMatches) != 2 {
		t.Fatalf("expected two custom match groups, got %+v", summary.CustomMatches)
	}
	if summary.CustomMatches[0].Name != "Firebase Test Lab" ||
		len(summary.CustomMatches[0].Matches) != 1 ||
		summary.CustomMatches[0].Matches[0] != "https://console.firebase.google.com/project/sample/testlab/histories/bh.123" {
		t.Fatalf("unexpected Firebase matches: %+v", summary.CustomMatches[0])
	}
	if summary.CustomMatches[1].Name != "emulator.wtf" ||
		len(summary.CustomMatches[1].Matches) != 1 ||
		summary.CustomMatches[1].Matches[0] != "https://app.emulator.wtf/runs/abc123" {
		t.Fatalf("unexpected emulator.wtf matches: %+v", summary.CustomMatches[1])
	}
}

func TestReduceFallsBackToAvailableArtifactsForWarmAssemble(t *testing.T) {
	projectDir := t.TempDir()
	writeGeneratedFile(t, filepath.Join(projectDir, "androidApp", "build", "outputs", "apk", "debug", "androidApp-debug.apk"), "apk")
	writeGeneratedFile(t, filepath.Join(projectDir, "benchmark", "build", "outputs", "apk", "debug", "benchmark-debug.apk"), "apk")
	snapshot := artifacts.Capture(projectDir)

	command := gradle.Command{
		Executable: "/tmp/gradlew",
		Args:       []string{"--console=plain", ":androidApp:assembleDebug"},
		ProjectDir: projectDir,
		Source:     gradle.SourceWrapper,
	}
	result := runner.Result{
		ExitCode:         0,
		Duration:         3 * time.Second,
		StartTime:        time.Now(),
		ArtifactSnapshot: snapshot,
		RawLogPath: writeTestLog(t, []string{
			"> Task :androidApp:assembleDebug UP-TO-DATE",
			"BUILD SUCCESSFUL in 3s",
		}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce warm assemble log: %v", err)
	}

	if !containsArtifact(summary.Artifacts, "APK", "androidApp/build/outputs/apk/debug/androidApp-debug.apk") {
		t.Fatalf("expected warm assemble to surface existing apk, got %+v", summary.Artifacts)
	}
	if containsArtifact(summary.Artifacts, "APK", "benchmark/build/outputs/apk/debug/benchmark-debug.apk") {
		t.Fatalf("did not expect warm assemble fallback to include unrelated module artifact, got %+v", summary.Artifacts)
	}
	if summary.ArtifactScan == nil || summary.ArtifactScan.Discovered != 1 || summary.ArtifactScan.Reported != 1 || summary.ArtifactScan.Skipped != 0 || summary.ArtifactScan.Truncated {
		t.Fatalf("expected truthful scoped artifact metadata, got %+v", summary.ArtifactScan)
	}
}

func TestReduceUsesFullArgsForLateSemanticTasks(t *testing.T) {
	projectDir := t.TempDir()
	writeGeneratedFile(t, filepath.Join(projectDir, "app", "build", "outputs", "apk", "debug", "app-debug.apk"), "apk")
	writeGeneratedFile(t, filepath.Join(projectDir, "other", "build", "outputs", "apk", "debug", "other-debug.apk"), "apk")
	writeGeneratedFile(t, filepath.Join(projectDir, "build", "test-results", "test", "TEST-example.xml"), `<testsuite><testcase name="passes" classname="example.Test"></testcase></testsuite>`)
	snapshot := artifacts.Capture(projectDir)

	lateArgs := func(task string) []string {
		args := make([]string, maxCommandArgs+1)
		for i := range args {
			args[i] = "--stacktrace"
		}
		return append(args, task)
	}
	reduce := func(t *testing.T, task string) Summary {
		t.Helper()
		logLines := []string{"BUILD SUCCESSFUL in 1s"}
		if task == "tasks" {
			logLines = []string{"informational report", "BUILD SUCCESSFUL in 1s"}
		}
		summary, err := Reduce(gradle.Command{
			Executable: "/tmp/gradlew",
			Args:       lateArgs(task),
			ProjectDir: projectDir,
			Source:     gradle.SourceWrapper,
		}, runner.Result{
			ExitCode:         0,
			Duration:         time.Second,
			StartTime:        time.Now(),
			ArtifactSnapshot: snapshot,
			RawLogPath:       writeTestLog(t, logLines),
		})
		if err != nil {
			t.Fatalf("reduce late %s command: %v", task, err)
		}
		if len(summary.Command) != maxCommandArgs+1 || contains(summary.Command, task) {
			t.Fatalf("expected late task to stay outside bounded command metadata, got %v", summary.Command)
		}
		return summary
	}

	if summary := reduce(t, "test"); summary.JUnitScan == nil || summary.JUnitScan.Parsed != 1 || summary.PassedTestCount != 1 {
		t.Fatalf("expected late test task to enable JUnit fallback, got %+v", summary)
	}
	if summary := reduce(t, "assemble"); !containsArtifact(summary.Artifacts, "APK", "app/build/outputs/apk/debug/app-debug.apk") {
		t.Fatalf("expected late assemble task to enable artifact fallback, got %+v", summary.Artifacts)
	}
	if summary := reduce(t, ":app:assembleDebug"); !containsArtifact(summary.Artifacts, "APK", "app/build/outputs/apk/debug/app-debug.apk") || containsArtifact(summary.Artifacts, "APK", "other/build/outputs/apk/debug/other-debug.apk") {
		t.Fatalf("expected late scoped assemble task to select only app artifacts, got %+v", summary.Artifacts)
	}
	if summary := reduce(t, "tasks"); !contains(summary.ReportLines, "informational report") {
		t.Fatalf("expected late informational task to preserve report lines, got %+v", summary.ReportLines)
	}
}

func TestReduceWarmFallbackRetainsHintUnderExcludedBuildSrcRoot(t *testing.T) {
	projectDir := t.TempDir()
	path := filepath.Join(projectDir, "buildSrc", "build", "libs", "convention.jar")
	writeGeneratedFile(t, path, "jar")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat warm artifact: %v", err)
	}
	snapshot := artifacts.Capture(projectDir)

	command := gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"--console=plain", ":buildSrc:assemble"},
		ProjectDir: projectDir,
		Source:     gradle.SourceSystem,
	}
	result := runner.Result{
		ExitCode:         0,
		Duration:         time.Second,
		StartTime:        info.ModTime().Add(2 * time.Second),
		ArtifactSnapshot: snapshot,
		RawLogPath: writeTestLog(t, []string{
			"Generated output: ./buildSrc/build/libs/convention.jar",
			"BUILD SUCCESSFUL in 1s",
		}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce warm excluded buildSrc artifact: %v", err)
	}
	if !containsArtifact(summary.Artifacts, "JAR", "buildSrc/build/libs/convention.jar") {
		t.Fatalf("expected warm hint fallback under excluded buildSrc root, got %+v", summary.Artifacts)
	}
	if summary.ArtifactScan == nil || summary.ArtifactScan.Discovered != 1 || summary.ArtifactScan.Reported != 1 || summary.ArtifactScan.Skipped != 0 || summary.ArtifactScan.Truncated {
		t.Fatalf("expected truthful warm fallback metadata, got %+v", summary.ArtifactScan)
	}
}

func TestReduceWarmFallbackAppliesProjectScopeBeforeArtifactCap(t *testing.T) {
	projectDir := t.TempDir()
	for i := 0; i < 25; i++ {
		writeGeneratedFile(t, filepath.Join(projectDir, "unrelated", "build", "outputs", "apk", "debug", fmt.Sprintf("unrelated-%03d.apk", i)), "apk")
	}
	writeGeneratedFile(t, filepath.Join(projectDir, "target", "build", "libs", "target.jar"), "jar")
	snapshot := artifacts.Capture(projectDir)

	command := gradle.Command{
		Executable: "/tmp/gradlew",
		Args:       []string{"--console=plain", ":target:assemble"},
		ProjectDir: projectDir,
		Source:     gradle.SourceWrapper,
	}
	result := runner.Result{
		ExitCode:         0,
		Duration:         3 * time.Second,
		StartTime:        time.Now(),
		ArtifactSnapshot: snapshot,
		RawLogPath: writeTestLog(t, []string{
			"> Task :target:assemble UP-TO-DATE",
			"BUILD SUCCESSFUL in 3s",
		}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce scoped warm assemble log: %v", err)
	}
	if len(summary.Artifacts) != 1 || !containsArtifact(summary.Artifacts, "JAR", "target/build/libs/target.jar") {
		t.Fatalf("expected only scoped target artifact, got %+v", summary.Artifacts)
	}
	if summary.ArtifactScan == nil || summary.ArtifactScan.Discovered != 1 || summary.ArtifactScan.Reported != 1 || summary.ArtifactScan.Skipped != 0 || summary.ArtifactScan.Truncated {
		t.Fatalf("expected truthful scoped artifact metadata, got %+v", summary.ArtifactScan)
	}
}

func TestReduceWarmFallbackWithNoMatchingArtifactsStaysEmpty(t *testing.T) {
	projectDir := t.TempDir()
	for i := 0; i < 25; i++ {
		writeGeneratedFile(t, filepath.Join(projectDir, "unrelated", "build", "outputs", "apk", "debug", fmt.Sprintf("unrelated-%03d.apk", i)), "apk")
	}
	snapshot := artifacts.Capture(projectDir)

	command := gradle.Command{
		Executable: "/tmp/gradlew",
		Args:       []string{"--console=plain", ":missing:assemble"},
		ProjectDir: projectDir,
		Source:     gradle.SourceWrapper,
	}
	result := runner.Result{
		ExitCode:         0,
		Duration:         3 * time.Second,
		StartTime:        time.Now(),
		ArtifactSnapshot: snapshot,
		RawLogPath: writeTestLog(t, []string{
			"> Task :missing:assemble UP-TO-DATE",
			"BUILD SUCCESSFUL in 3s",
		}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce empty scoped warm assemble log: %v", err)
	}
	if len(summary.Artifacts) != 0 {
		t.Fatalf("expected no artifacts for empty scope, got %+v", summary.Artifacts)
	}
	if summary.ArtifactScan != nil && (summary.ArtifactScan.Discovered != 0 || summary.ArtifactScan.Reported != 0 || summary.ArtifactScan.Skipped != 0) {
		t.Fatalf("expected empty scoped metadata, got %+v", summary.ArtifactScan)
	}
}

func TestReduceSanitizesJUnitScanErrorText(t *testing.T) {
	projectDir := t.TempDir()
	path := filepath.Join(projectDir, "module", "build", "test-results", "test", "TEST-bad.xml")
	metadata := &JUnitScanMetadata{}
	addJUnitScanError(metadata, projectDir, path, &fs.PathError{Op: "open", Path: path, Err: fmt.Errorf("permission denied")})

	encoded, err := json.Marshal(metadata)
	if err != nil {
		t.Fatalf("marshal junit metadata: %v", err)
	}
	if strings.Contains(string(encoded), projectDir) {
		t.Fatalf("machine scan error leaked project directory %q: %s", projectDir, encoded)
	}
	for _, scanError := range metadata.Errors {
		if strings.Contains(scanError, projectDir) {
			t.Fatalf("scan error leaked project directory %q: %q", projectDir, scanError)
		}
	}
}

func TestReduceDoesNotFallbackToAvailableArtifactsForNonArtifactTasks(t *testing.T) {
	projectDir := t.TempDir()
	writeGeneratedFile(t, filepath.Join(projectDir, "androidApp", "build", "outputs", "apk", "debug", "androidApp-debug.apk"), "apk")
	snapshot := artifacts.Capture(projectDir)

	command := gradle.Command{
		Executable: "/tmp/gradlew",
		Args:       []string{"--console=plain", "test"},
		ProjectDir: projectDir,
		Source:     gradle.SourceWrapper,
	}
	result := runner.Result{
		ExitCode:         0,
		Duration:         2 * time.Second,
		StartTime:        time.Now(),
		ArtifactSnapshot: snapshot,
		RawLogPath: writeTestLog(t, []string{
			"> Task :test UP-TO-DATE",
			"BUILD SUCCESSFUL in 2s",
		}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce warm test log: %v", err)
	}

	if len(summary.Artifacts) != 0 {
		t.Fatalf("expected non-artifact task to avoid stale artifact fallback, got %+v", summary.Artifacts)
	}
}

func TestReduceCapturesContextAndStripsANSI(t *testing.T) {
	command := gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"--console=plain", "build"},
		ProjectDir: "/tmp/project",
		Source:     gradle.SourceSystem,
	}
	result := runner.Result{
		ExitCode: 1,
		Duration: time.Second,
		RawLogPath: writeTestLog(t, []string{
			"\x1b[31mwarning: noisy warning 1\x1b[0m",
			"\x1b[31mwarning: noisy warning 2\x1b[0m",
			"\x1b[31mwarning: noisy warning 3\x1b[0m",
			"\x1b[31mwarning: noisy warning 4\x1b[0m",
			"\x1b[31mwarning: noisy warning 5\x1b[0m",
			"\x1b[31mwarning: noisy warning 6\x1b[0m",
			"\x1b[31mwarning: noisy warning 7\x1b[0m",
			"\x1b[31mwarning: noisy warning 8\x1b[0m",
			"\x1b[31mwarning: noisy warning 9\x1b[0m",
			"\x1b[31mwarning: noisy warning 10\x1b[0m",
			"\x1b[31mFAILURE: Build failed with an exception.\x1b[0m",
			"* What went wrong:",
			"Execution failed for task ':app:test'.",
			"> There were failing tests. See the report at: build/reports/tests/test/index.html",
			"BUILD FAILED in 2s",
		}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce ansi/context log: %v", err)
	}

	if summary.WarningCount != 10 {
		t.Fatalf("expected 10 warnings, got %d", summary.WarningCount)
	}
	if !contains(summary.ImportantLines, "FAILURE: Build failed with an exception.") {
		t.Fatalf("expected failure line in important lines: %v", summary.ImportantLines)
	}
	if !contains(summary.ImportantLines, "Execution failed for task ':app:test'.") {
		t.Fatalf("expected context line in important lines: %v", summary.ImportantLines)
	}
	if !contains(summary.ImportantLines, "> There were failing tests. See the report at: build/reports/tests/test/index.html") {
		t.Fatalf("expected follow-up context line in important lines: %v", summary.ImportantLines)
	}
}

func TestReduceContextCaptureIgnoresBlankLines(t *testing.T) {
	command := gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"--console=plain", "build"},
		ProjectDir: "/tmp/project",
		Source:     gradle.SourceSystem,
	}
	result := runner.Result{
		ExitCode: 1,
		Duration: time.Second,
		RawLogPath: writeTestLog(t, []string{
			"FAILURE: Build failed with an exception.",
			"* What went wrong:",
			"",
			"Execution failed for task ':app:test'.",
			"",
			"> The failing test report is available at: build/reports/tests/test/index.html",
			"BUILD FAILED in 2s",
		}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce blank-line context log: %v", err)
	}

	if !contains(summary.ImportantLines, "Execution failed for task ':app:test'.") {
		t.Fatalf("expected first context line in important lines: %v", summary.ImportantLines)
	}
	if !contains(summary.ImportantLines, "> The failing test report is available at: build/reports/tests/test/index.html") {
		t.Fatalf("expected second context line in important lines: %v", summary.ImportantLines)
	}
}

func TestReduceBoundsUnterminatedLineHintAcquisition(t *testing.T) {
	projectDir := t.TempDir()
	startTime := time.Now()
	latePath := filepath.Join(projectDir, "custom-output", "late.jar")
	writeGeneratedFile(t, latePath, "jar")

	command := gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"--console=plain", "build"},
		ProjectDir: projectDir,
		Source:     gradle.SourceSystem,
	}
	result := runner.Result{
		ExitCode:   0,
		Duration:   time.Second,
		StartTime:  startTime,
		RawLogPath: writeTestLog(t, []string{strings.Repeat("x", (1<<20)+1) + " ./custom-output/late.jar", "BUILD SUCCESSFUL in 1s"}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce oversized unterminated line: %v", err)
	}
	if summary.RawInput == nil || !summary.RawInput.Partial || summary.RawInput.TruncatedLines != 1 {
		t.Fatalf("expected explicit raw input truncation metadata, got %+v", summary.RawInput)
	}
	if summary.ArtifactHintScan != nil {
		t.Fatalf("expected no artifact hint metadata for a non-artifact fragmented line, got %+v", summary.ArtifactHintScan)
	}
	if len(summary.Artifacts) != 0 {
		t.Fatalf("expected discarded hints after the bounded prefix, got artifacts=%+v", summary.Artifacts)
	}
	if summary.BuildStatusLine != "BUILD SUCCESSFUL in 1s" {
		t.Fatalf("expected reducer to continue after oversized line, got %q", summary.BuildStatusLine)
	}
}

func TestReduceHandlesVeryLongLines(t *testing.T) {
	command := gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"--console=plain", "build"},
		ProjectDir: "/tmp/project",
		Source:     gradle.SourceSystem,
	}
	result := runner.Result{
		ExitCode: 0,
		Duration: time.Second,
		RawLogPath: writeTestLog(t, []string{
			strings.Repeat("x", 1_500_000),
			"BUILD SUCCESSFUL in 1s",
		}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce long-line log: %v", err)
	}
	if summary.BuildStatusLine != "BUILD SUCCESSFUL in 1s" {
		t.Fatalf("unexpected build status line: %q", summary.BuildStatusLine)
	}
}

func TestReduceEnrichesFailedTestsFromJUnitXml(t *testing.T) {
	projectDir := t.TempDir()
	reportDir := filepath.Join(projectDir, "app", "build", "test-results", "test")
	if err := os.MkdirAll(reportDir, 0o755); err != nil {
		t.Fatalf("mkdir report dir: %v", err)
	}

	report := `<?xml version="1.0" encoding="UTF-8"?>
<testsuite name="example.FailingTest" tests="2" skipped="0" failures="1" errors="0">
  <testcase name="passes()" classname="example.FailingTest"></testcase>
  <testcase name="intentionalFailure()" classname="example.FailingTest">
    <failure message="org.opentest4j.AssertionFailedError: expected: &lt;expected&gt; but was: &lt;hello, build-brief&gt;" type="org.opentest4j.AssertionFailedError">org.opentest4j.AssertionFailedError: expected: &lt;expected&gt; but was: &lt;hello, build-brief&gt;
	at org.junit.jupiter.api.Assertions.assertEquals(Assertions.java:1145)
	at example.FailingTest.intentionalFailure(FailingTest.java:10)
</failure>
  </testcase>
</testsuite>`
	if err := os.WriteFile(filepath.Join(reportDir, "TEST-example.FailingTest.xml"), []byte(report), 0o644); err != nil {
		t.Fatalf("write junit report: %v", err)
	}

	command := gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"--console=plain", "test", "--tests", "example.FailingTest"},
		ProjectDir: projectDir,
		Source:     gradle.SourceSystem,
	}
	startTime := time.Now()
	result := runner.Result{
		ExitCode:  1,
		Duration:  time.Second,
		StartTime: startTime,
		RawLogPath: writeTestLog(t, []string{
			"> Task :app:test FAILED",
			"FailingTest > intentionalFailure() FAILED",
			"org.opentest4j.AssertionFailedError at FailingTest.java:10",
			"FAILURE: Build failed with an exception.",
			"* What went wrong:",
			"Execution failed for task ':app:test'.",
			"> There were failing tests. See the report at: file:///tmp/project/build/reports/tests/test/index.html",
			"BUILD FAILED in 500ms",
		}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce junit-enriched failure log: %v", err)
	}

	if summary.JUnitScan == nil || summary.JUnitScan.ResultsSource != "current_run" {
		t.Fatalf("expected current-run report provenance, got %+v", summary.JUnitScan)
	}
	if !contains(summary.FailedTests, "FailingTest > intentionalFailure()") {
		t.Fatalf("expected failed test to be present: %v", summary.FailedTests)
	}
	if summary.PassedTestCount != 1 || summary.FailedTestCount != 1 {
		t.Fatalf("expected junit counts 1 passed / 1 failed, got %d passed / %d failed", summary.PassedTestCount, summary.FailedTestCount)
	}
	if !contains(summary.ImportantLines, "FailingTest > intentionalFailure(): org.opentest4j.AssertionFailedError: expected: <expected> but was: <hello, build-brief>") {
		t.Fatalf("expected assertion detail in important lines: %v", summary.ImportantLines)
	}
	if !contains(summary.ImportantLines, "at example.FailingTest.intentionalFailure(FailingTest.java:10)") {
		t.Fatalf("expected user stack frame in important lines: %v", summary.ImportantLines)
	}
}

func TestReduceDoesNotReuseStaleJUnitCountsOnEarlyFailure(t *testing.T) {
	projectDir := t.TempDir()
	reportDir := filepath.Join(projectDir, "build", "test-results", "test")
	if err := os.MkdirAll(reportDir, 0o755); err != nil {
		t.Fatalf("mkdir report dir: %v", err)
	}

	report := `<?xml version="1.0" encoding="UTF-8"?>
<testsuite name="example.StaleSuite" tests="2" skipped="0" failures="0" errors="0">
  <testcase name="passesOne" classname="example.StaleSuite"></testcase>
  <testcase name="passesTwo" classname="example.StaleSuite"></testcase>
</testsuite>`
	reportPath := filepath.Join(reportDir, "TEST-example.StaleSuite.xml")
	if err := os.WriteFile(reportPath, []byte(report), 0o644); err != nil {
		t.Fatalf("write junit report: %v", err)
	}

	startTime := time.Now()
	oldTime := startTime.Add(-2 * time.Second)
	if err := os.Chtimes(reportPath, oldTime, oldTime); err != nil {
		t.Fatalf("age junit report: %v", err)
	}

	command := gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"--console=plain", "jvmTest"},
		ProjectDir: projectDir,
		Source:     gradle.SourceSystem,
	}
	result := runner.Result{
		ExitCode:  1,
		Duration:  time.Second,
		StartTime: startTime,
		RawLogPath: writeTestLog(t, []string{
			"FAILURE: Build failed with an exception.",
			"* What went wrong:",
			"Task 'jvmTest' not found in root project 'sample'.",
			"BUILD FAILED in 1s",
		}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce stale junit fallback failure: %v", err)
	}

	if summary.PassedTestCount != 0 || summary.FailedTestCount != 0 {
		t.Fatalf("expected no stale junit counts, got %d passed / %d failed", summary.PassedTestCount, summary.FailedTestCount)
	}
}

func TestReduceSuppressesStaleJUnitMetadataForSuccessfulAssemble(t *testing.T) {
	projectDir := t.TempDir()
	reportPath := filepath.Join(projectDir, "app", "build", "test-results", "test", "TEST-stale.xml")
	writeGeneratedFile(t, reportPath, `<testsuite><testcase name="passes" classname="example.StaleTest"/></testsuite>`)
	startTime := time.Now()
	stale := startTime.Add(-2 * time.Second)
	if err := os.Chtimes(reportPath, stale, stale); err != nil {
		t.Fatalf("age stale JUnit report: %v", err)
	}

	summary, err := Reduce(gradle.Command{
		Executable: "/tmp/gradlew",
		Args:       []string{"--console=plain", "assemble"},
		ProjectDir: projectDir,
		Source:     gradle.SourceWrapper,
	}, runner.Result{
		ExitCode:   0,
		Duration:   time.Second,
		StartTime:  startTime,
		RawLogPath: writeTestLog(t, []string{"> Task :assemble UP-TO-DATE", "BUILD SUCCESSFUL in 1s"}),
	})
	if err != nil {
		t.Fatalf("reduce stale successful assemble: %v", err)
	}
	if summary.JUnitScan != nil {
		t.Fatalf("stale JUnit reports must not attach scan metadata: %+v", summary.JUnitScan)
	}
}

func TestReduceSuppressesOverCapStaleJUnitMetadataForSuccessfulAssemble(t *testing.T) {
	projectDir := t.TempDir()
	reportDir := filepath.Join(projectDir, "module", "build", "test-results", "test")
	if err := os.MkdirAll(reportDir, 0o755); err != nil {
		t.Fatalf("mkdir report dir: %v", err)
	}
	startTime := time.Now()
	stale := startTime.Add(-2 * time.Second)
	for i := 0; i < maxJUnitReportFiles+1; i++ {
		path := filepath.Join(reportDir, fmt.Sprintf("TEST-stale-%03d.xml", i))
		writeGeneratedFile(t, path, `<testsuite><testcase name="stale" classname="example.StaleTest"/></testsuite>`)
		if err := os.Chtimes(path, stale, stale); err != nil {
			t.Fatalf("age stale JUnit report %s: %v", path, err)
		}
	}

	summary, err := Reduce(gradle.Command{
		Executable: "/tmp/gradlew",
		Args:       []string{"--console=plain", "assemble"},
		ProjectDir: projectDir,
		Source:     gradle.SourceWrapper,
	}, runner.Result{
		ExitCode:   0,
		Duration:   time.Second,
		StartTime:  startTime,
		RawLogPath: writeTestLog(t, []string{"BUILD SUCCESSFUL in 1s"}),
	})
	if err != nil {
		t.Fatalf("reduce stale successful assemble: %v", err)
	}
	if summary.JUnitScan != nil {
		t.Fatalf("over-cap stale JUnit reports must not attach scan metadata: %+v", summary.JUnitScan)
	}
}

func TestReduceFindsFreshJUnitReportPastStaleReportsRegardlessOfWalkOrder(t *testing.T) {
	for _, freshFirst := range []bool{true, false} {
		t.Run(fmt.Sprintf("fresh_first_%t", freshFirst), func(t *testing.T) {
			projectDir := t.TempDir()
			reportDir := filepath.Join(projectDir, "module", "build", "test-results", "test")
			if err := os.MkdirAll(reportDir, 0o755); err != nil {
				t.Fatalf("mkdir report dir: %v", err)
			}
			startTime := time.Now()
			stale := startTime.Add(-2 * time.Second)
			for i := 0; i < maxJUnitReportFiles+1; i++ {
				name := fmt.Sprintf("TEST-%s-stale-%03d.xml", map[bool]string{true: "z", false: "a"}[freshFirst], i)
				path := filepath.Join(reportDir, name)
				writeGeneratedFile(t, path, `<testsuite><testcase name="stale" classname="example.StaleTest"/></testsuite>`)
				if err := os.Chtimes(path, stale, stale); err != nil {
					t.Fatalf("age stale JUnit report %s: %v", path, err)
				}
			}
			freshName := map[bool]string{true: "TEST-a-fresh.xml", false: "TEST-z-fresh.xml"}[freshFirst]
			writeGeneratedFile(t, filepath.Join(reportDir, freshName), `<testsuite><testcase name="fresh" classname="example.FreshTest"/></testsuite>`)

			summary, err := Reduce(gradle.Command{
				Executable: "/tmp/gradlew",
				Args:       []string{"--console=plain", "assemble"},
				ProjectDir: projectDir,
				Source:     gradle.SourceWrapper,
			}, runner.Result{
				ExitCode:   0,
				Duration:   time.Second,
				StartTime:  startTime,
				RawLogPath: writeTestLog(t, []string{"BUILD SUCCESSFUL in 1s"}),
			})
			if err != nil {
				t.Fatalf("reduce fresh JUnit report: %v", err)
			}
			if summary.JUnitScan == nil || summary.JUnitScan.Discovered != 1 || summary.JUnitScan.Parsed != 1 || summary.JUnitScan.Skipped != 0 || summary.JUnitScan.Truncated {
				t.Fatalf("expected only fresh JUnit report without truncation metadata, got %+v", summary.JUnitScan)
			}
			if summary.PassedTestCount != 1 {
				t.Fatalf("expected fresh JUnit report to be parsed, got %+v", summary)
			}
		})
	}
}

func TestReduceUsesJUnitReportTargetMetadataForSymlinks(t *testing.T) {
	t.Run("old link to fresh target is parsed", func(t *testing.T) {
		projectDir := t.TempDir()
		reportDir := filepath.Join(projectDir, "module", "build", "test-results", "test")
		targetPath := filepath.Join(projectDir, "reports", "fresh.xml")
		writeGeneratedFile(t, targetPath, `<testsuite><testcase name="fresh" classname="ExampleTest"/></testsuite>`)
		linkPath := filepath.Join(reportDir, "TEST-fresh.xml")
		if err := os.MkdirAll(reportDir, 0o755); err != nil {
			t.Fatalf("mkdir report dir: %v", err)
		}
		if err := os.Symlink(targetPath, linkPath); err != nil {
			if errors.Is(err, fs.ErrPermission) {
				t.Skipf("symlinks unavailable: %v", err)
			}
			t.Fatalf("create JUnit report symlink: %v", err)
		}
		startTime := time.Now().Add(2 * time.Second)
		linkInfo, err := os.Lstat(linkPath)
		if err != nil {
			t.Fatalf("stat JUnit report symlink: %v", err)
		}
		if !linkInfo.ModTime().Before(startTime.Add(-junitTimeSkew)) {
			t.Fatalf("expected an old JUnit symlink, got %v", linkInfo.ModTime())
		}
		if err := os.Chtimes(targetPath, startTime, startTime); err != nil {
			t.Fatalf("freshen JUnit target: %v", err)
		}

		summary, err := Reduce(gradle.Command{Args: []string{"test"}, ProjectDir: projectDir}, runner.Result{ExitCode: 0, StartTime: startTime, RawLogPath: writeTestLog(t, []string{"BUILD SUCCESSFUL"})})
		if err != nil {
			t.Fatalf("reduce symlinked fresh JUnit report: %v", err)
		}
		if summary.JUnitScan == nil || summary.JUnitScan.Parsed != 1 || summary.PassedTestCount != 1 {
			t.Fatalf("expected fresh target report to be parsed, got %+v", summary)
		}
	})

	t.Run("fresh link to stale target is excluded", func(t *testing.T) {
		projectDir := t.TempDir()
		reportDir := filepath.Join(projectDir, "module", "build", "test-results", "test")
		targetPath := filepath.Join(projectDir, "reports", "stale.xml")
		writeGeneratedFile(t, targetPath, `<testsuite><testcase name="stale" classname="ExampleTest"/></testsuite>`)
		stale := time.Now().Add(-2 * time.Second)
		if err := os.Chtimes(targetPath, stale, stale); err != nil {
			t.Fatalf("age JUnit target: %v", err)
		}
		if err := os.MkdirAll(reportDir, 0o755); err != nil {
			t.Fatalf("mkdir report dir: %v", err)
		}
		if err := os.Symlink(targetPath, filepath.Join(reportDir, "TEST-stale.xml")); err != nil {
			if errors.Is(err, fs.ErrPermission) {
				t.Skipf("symlinks unavailable: %v", err)
			}
			t.Fatalf("create JUnit report symlink: %v", err)
		}
		startTime := time.Now()

		summary, err := Reduce(gradle.Command{Args: []string{"assemble"}, ProjectDir: projectDir}, runner.Result{ExitCode: 0, StartTime: startTime, RawLogPath: writeTestLog(t, []string{"BUILD SUCCESSFUL"})})
		if err != nil {
			t.Fatalf("reduce symlinked stale JUnit report: %v", err)
		}
		if summary.JUnitScan != nil || summary.PassedTestCount != 0 {
			t.Fatalf("expected stale target report to be excluded, got %+v", summary)
		}
	})
}

func TestReduceReportsBrokenJUnitReportSymlinkSelectionErrors(t *testing.T) {
	projectDir := t.TempDir()
	reportDir := filepath.Join(projectDir, "module", "build", "test-results", "test")
	if err := os.MkdirAll(reportDir, 0o755); err != nil {
		t.Fatalf("mkdir report dir: %v", err)
	}
	linkPath := filepath.Join(reportDir, "TEST-broken.xml")
	if err := os.Symlink(filepath.Join(projectDir, "missing.xml"), linkPath); err != nil {
		if errors.Is(err, fs.ErrPermission) {
			t.Skipf("symlinks unavailable: %v", err)
		}
		t.Fatalf("create broken JUnit report symlink: %v", err)
	}

	summary, err := Reduce(gradle.Command{Args: []string{"test"}, ProjectDir: projectDir}, runner.Result{ExitCode: 1, StartTime: time.Now(), RawLogPath: writeTestLog(t, []string{"> Task :module:test FAILED", "FAILURE: Build failed with an exception.", "Execution failed for task ':module:test'.", "BUILD FAILED"})})
	if err != nil {
		t.Fatalf("reduce broken JUnit report symlink: %v", err)
	}
	if summary.JUnitScan == nil || summary.JUnitScan.ErrorCount != 1 || len(summary.JUnitScan.Errors) != 1 || !strings.Contains(summary.JUnitScan.Errors[0], "TEST-broken.xml") {
		t.Fatalf("expected truthful bounded broken-link error, got %+v", summary.JUnitScan)
	}
}

func TestReduceFindsFreshNestedJUnitReportPastUnrelatedEntries(t *testing.T) {
	projectDir := t.TempDir()
	paddingDir := filepath.Join(projectDir, "000-unrelated")
	if err := os.MkdirAll(paddingDir, 0o755); err != nil {
		t.Fatalf("mkdir padding directory: %v", err)
	}
	for i := 0; i <= maxJUnitWalkEntries; i++ {
		if err := os.WriteFile(filepath.Join(paddingDir, fmt.Sprintf("entry-%05d", i)), nil, 0o644); err != nil {
			t.Fatalf("write unrelated padding: %v", err)
		}
	}
	startTime := time.Now()
	freshPath := filepath.Join(projectDir, "999-module", "build", "test-results", "test", "TEST-fresh.xml")
	writeGeneratedFile(t, freshPath, `<testsuite><testcase name="fresh" classname="ExampleTest"/></testsuite>`)
	if err := os.Chtimes(freshPath, startTime, startTime); err != nil {
		t.Fatalf("freshen nested JUnit report: %v", err)
	}

	summary, err := Reduce(gradle.Command{Args: []string{"test"}, ProjectDir: projectDir}, runner.Result{ExitCode: 0, StartTime: startTime, RawLogPath: writeTestLog(t, []string{"BUILD SUCCESSFUL"})})
	if err != nil {
		t.Fatalf("reduce nested JUnit report after unrelated entries: %v", err)
	}
	if summary.JUnitScan == nil || summary.JUnitScan.WalkTruncated || summary.JUnitScan.Parsed != 1 || summary.PassedTestCount != 1 {
		t.Fatalf("expected nested report without walk truncation, got %+v", summary)
	}
}

func TestReduceTruncatesAfterMoreThanMaxJUnitWalkCandidates(t *testing.T) {
	projectDir := t.TempDir()
	reportDir := filepath.Join(projectDir, "module", "build", "test-results", "test")
	if err := os.MkdirAll(reportDir, 0o755); err != nil {
		t.Fatalf("mkdir report dir: %v", err)
	}
	for i := 0; i <= maxJUnitWalkEntries; i++ {
		writeGeneratedFile(t, filepath.Join(reportDir, fmt.Sprintf("TEST-%05d.xml", i)), `<testsuite><testcase name="candidate" classname="ExampleTest"/></testsuite>`)
	}

	summary, err := Reduce(gradle.Command{Args: []string{"test"}, ProjectDir: projectDir}, runner.Result{ExitCode: 0, RawLogPath: writeTestLog(t, []string{"BUILD SUCCESSFUL"})})
	if err != nil {
		t.Fatalf("reduce excess JUnit candidates: %v", err)
	}
	if summary.JUnitScan == nil || !summary.JUnitScan.WalkTruncated || !summary.JUnitScan.ReportingTruncated || summary.JUnitScan.Parsed != maxJUnitReportFiles {
		t.Fatalf("expected candidate-bound truncation after parsing retained reports, got %+v", summary.JUnitScan)
	}
}

func TestReduceDoesNotFallbackToEarlyStaleJUnitReportsWhenFreshWalkIsTruncated(t *testing.T) {
	projectDir := t.TempDir()
	stalePath := filepath.Join(projectDir, "000-stale", "build", "test-results", "test", "TEST-stale.xml")
	writeGeneratedFile(t, stalePath, `<testsuite><testcase name="stale" classname="example.StaleTest"/></testsuite>`)

	paddingDir := filepath.Join(projectDir, "100-padding", "build", "test-results", "test")
	if err := os.MkdirAll(paddingDir, 0o755); err != nil {
		t.Fatalf("mkdir JUnit candidate directory: %v", err)
	}
	for i := 0; i < maxJUnitWalkEntries; i++ {
		path := filepath.Join(paddingDir, fmt.Sprintf("TEST-padding-%05d.xml", i))
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatalf("write JUnit candidate %s: %v", path, err)
		}
	}
	freshPath := filepath.Join(projectDir, "999-fresh", "build", "test-results", "test", "TEST-fresh.xml")
	writeGeneratedFile(t, freshPath, `<testsuite><testcase name="fresh" classname="example.FreshTest"/></testsuite>`)

	// Start after all fixtures exist, with enough skew that every padding file
	// is deterministically stale even if fixture creation is slow.
	startTime := time.Now().Add(2 * junitTimeSkew)
	stale := startTime.Add(-2 * junitTimeSkew)
	if err := os.Chtimes(stalePath, stale, stale); err != nil {
		t.Fatalf("age stale JUnit report: %v", err)
	}
	if err := os.Chtimes(freshPath, startTime, startTime); err != nil {
		t.Fatalf("set fresh JUnit report time: %v", err)
	}

	summary, err := Reduce(gradle.Command{
		Executable: "/tmp/gradlew",
		Args:       []string{"--console=plain", "test"},
		ProjectDir: projectDir,
		Source:     gradle.SourceWrapper,
	}, runner.Result{
		ExitCode:   0,
		Duration:   time.Second,
		StartTime:  startTime,
		RawLogPath: writeTestLog(t, []string{"BUILD SUCCESSFUL in 1s"}),
	})
	if err != nil {
		t.Fatalf("reduce truncated fresh JUnit walk: %v", err)
	}
	if summary.PassedTestCount != 0 || summary.FailedTestCount != 0 {
		t.Fatalf("must not parse stale fallback after incomplete fresh scan, got %d passed / %d failed", summary.PassedTestCount, summary.FailedTestCount)
	}
	if summary.JUnitScan == nil || !summary.JUnitScan.WalkTruncated || summary.JUnitScan.Discovered != 0 || summary.JUnitScan.Parsed != 0 {
		t.Fatalf("expected walk-only JUnit scan metadata, got %+v", summary.JUnitScan)
	}
	encoded, err := json.Marshal(summary)
	if err != nil {
		t.Fatalf("marshal walk-only JUnit scan metadata: %v", err)
	}
	var compatibility struct {
		JUnitScan *struct {
			Truncated bool `json:"truncated"`
		} `json:"junit_scan"`
	}
	if err := json.Unmarshal(encoded, &compatibility); err != nil {
		t.Fatalf("decode legacy walk-only JUnit scan metadata: %v", err)
	}
	if compatibility.JUnitScan == nil || !compatibility.JUnitScan.Truncated {
		t.Fatalf("expected legacy truncated flag for walk-only JUnit scan, got %s", encoded)
	}
	walkWarning := "JUnit report scan incomplete: discovered 0, parsed 0, skipped 0 (walk limit reached)"
	if !contains(summary.Warnings, walkWarning) {
		t.Fatalf("expected walk truncation warning, got %v", summary.Warnings)
	}
	if contains(summary.Warnings, "truncated at the reporting limit") {
		t.Fatalf("walk-only truncation must not be labeled as a reporting limit, got %v", summary.Warnings)
	}
	if summary.Reducer == nil || !summary.Reducer.Partial {
		t.Fatalf("expected partial reducer metadata, got %+v", summary.Reducer)
	}
	for _, field := range []string{"junit_scan", "failed_tests", "passed_test_count", "failed_test_count", "important_lines"} {
		if !contains(summary.Reducer.PartialFields, field) {
			t.Fatalf("expected walk truncation to mark %q partial, got %+v", field, summary.Reducer.PartialFields)
		}
	}
}

func TestReduceReportsJUnitScanTruncation(t *testing.T) {
	projectDir := t.TempDir()
	reportDir := filepath.Join(projectDir, "module", "build", "test-results", "test")
	if err := os.MkdirAll(reportDir, 0o755); err != nil {
		t.Fatalf("mkdir report dir: %v", err)
	}

	for i := 0; i < maxJUnitReportFiles+1; i++ {
		report := fmt.Sprintf(`<testsuite><testcase name="test-%03d" classname="ExampleTest"></testcase></testsuite>`, i)
		path := filepath.Join(reportDir, fmt.Sprintf("TEST-%03d.xml", i))
		if err := os.WriteFile(path, []byte(report), 0o644); err != nil {
			t.Fatalf("write junit report %s: %v", path, err)
		}
	}

	command := gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"--console=plain", "test"},
		ProjectDir: projectDir,
		Source:     gradle.SourceSystem,
	}
	result := runner.Result{
		ExitCode:   0,
		Duration:   time.Second,
		RawLogPath: writeTestLog(t, []string{"BUILD SUCCESSFUL in 1s"}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce truncated junit scan: %v", err)
	}
	if summary.JUnitScan == nil {
		t.Fatal("expected junit scan metadata")
	}
	if summary.JUnitScan.Discovered != maxJUnitReportFiles+1 || summary.JUnitScan.Parsed != maxJUnitReportFiles {
		t.Fatalf("unexpected junit scan counts: %+v", summary.JUnitScan)
	}
	if summary.JUnitScan.Skipped != 1 || !summary.JUnitScan.Truncated {
		t.Fatalf("expected one skipped report and truncation, got %+v", summary.JUnitScan)
	}
}

func TestJUnitScanIncompleteWarningComposesAllActiveReasons(t *testing.T) {
	tests := []struct {
		name     string
		scan     JUnitScanMetadata
		expected string
	}{
		{name: "file byte", scan: JUnitScanMetadata{FileBytesTruncated: true, Truncated: true}, expected: " (file byte limit reached)"},
		{name: "reporting", scan: JUnitScanMetadata{ReportingTruncated: true, Truncated: true}, expected: " (truncated at the reporting limit)"},
		{name: "walk", scan: JUnitScanMetadata{WalkTruncated: true, Truncated: true}, expected: " (walk limit reached)"},
		{name: "file byte and reporting", scan: JUnitScanMetadata{FileBytesTruncated: true, ReportingTruncated: true, Truncated: true}, expected: " (file byte limit reached) (truncated at the reporting limit)"},
		{name: "file byte and walk", scan: JUnitScanMetadata{FileBytesTruncated: true, WalkTruncated: true, Truncated: true}, expected: " (file byte limit reached) (walk limit reached)"},
		{name: "reporting and walk", scan: JUnitScanMetadata{ReportingTruncated: true, WalkTruncated: true, Truncated: true}, expected: " (truncated at the reporting limit) (walk limit reached)"},
		{name: "all", scan: JUnitScanMetadata{FileBytesTruncated: true, ReportingTruncated: true, WalkTruncated: true, Truncated: true}, expected: " (file byte limit reached) (truncated at the reporting limit) (walk limit reached)"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := junitScanIncompleteWarning(&test.scan)
			const prefix = "JUnit report scan incomplete: discovered 0, parsed 0, skipped 0"
			if got != prefix+test.expected {
				t.Errorf("warning = %q, want %q", got, prefix+test.expected)
			}
		})
	}
}

func TestJUnitScanMetadataJSONIncludesEachActiveIncompletenessReason(t *testing.T) {
	tests := []struct {
		name string
		scan JUnitScanMetadata
	}{
		{name: "file byte", scan: JUnitScanMetadata{FileBytesTruncated: true, Truncated: true}},
		{name: "reporting", scan: JUnitScanMetadata{ReportingTruncated: true, Truncated: true}},
		{name: "walk", scan: JUnitScanMetadata{WalkTruncated: true, Truncated: true}},
		{name: "file byte and reporting", scan: JUnitScanMetadata{FileBytesTruncated: true, ReportingTruncated: true, Truncated: true}},
		{name: "file byte and walk", scan: JUnitScanMetadata{FileBytesTruncated: true, WalkTruncated: true, Truncated: true}},
		{name: "reporting and walk", scan: JUnitScanMetadata{ReportingTruncated: true, WalkTruncated: true, Truncated: true}},
		{name: "all", scan: JUnitScanMetadata{FileBytesTruncated: true, ReportingTruncated: true, WalkTruncated: true, Truncated: true}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			encoded, err := json.Marshal(test.scan)
			if err != nil {
				t.Fatalf("marshal JUnit scan metadata: %v", err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(encoded, &fields); err != nil {
				t.Fatalf("decode JUnit scan metadata: %v", err)
			}
			for field, expected := range map[string]bool{
				"file_bytes_truncated": test.scan.FileBytesTruncated,
				"reporting_truncated":  test.scan.ReportingTruncated,
				"walk_truncated":       test.scan.WalkTruncated,
				"truncated":            true,
			} {
				_, present := fields[field]
				if present != expected {
					t.Errorf("JSON field %q present = %t, want %t: %s", field, present, expected, encoded)
				}
			}
		})
	}
}

func TestReduceReportsMalformedAndUnreadableJUnitReports(t *testing.T) {
	projectDir := t.TempDir()
	reportDir := filepath.Join(projectDir, "module", "build", "test-results", "test")
	if err := os.MkdirAll(reportDir, 0o755); err != nil {
		t.Fatalf("mkdir report dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(reportDir, "TEST-bad.xml"), []byte("<testsuite><broken>"), 0o644); err != nil {
		t.Fatalf("write malformed junit report: %v", err)
	}
	if err := os.Mkdir(filepath.Join(reportDir, "TEST-unreadable.xml"), 0o755); err != nil {
		t.Fatalf("mkdir unreadable junit report: %v", err)
	}

	command := gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"--console=plain", "test"},
		ProjectDir: projectDir,
		Source:     gradle.SourceSystem,
	}
	result := runner.Result{
		ExitCode:  1,
		Duration:  time.Second,
		StartTime: time.Now(),
		RawLogPath: writeTestLog(t, []string{
			"> Task :module:test FAILED",
			"FAILURE: Build failed with an exception.",
			"Execution failed for task ':module:test'.",
			"BUILD FAILED in 1s",
		}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce malformed/unreadable junit reports: %v", err)
	}
	if summary.JUnitScan == nil {
		t.Fatal("expected junit scan metadata")
	}
	if summary.JUnitScan.Discovered != 2 || summary.JUnitScan.Parsed != 0 || summary.JUnitScan.Skipped != 2 {
		t.Fatalf("unexpected junit scan counts: %+v", summary.JUnitScan)
	}
	if len(summary.JUnitScan.Errors) != 2 {
		t.Fatalf("expected two junit scan errors, got %+v", summary.JUnitScan)
	}
	if len(summary.Warnings) == 0 {
		t.Fatal("expected malformed/unreadable junit warning")
	}
}

func TestReduceReportsAllJUnitScanErrorsAndRelativePaths(t *testing.T) {
	projectDir := t.TempDir()
	reportDir := filepath.Join(projectDir, "module", "build", "test-results", "test")
	if err := os.MkdirAll(reportDir, 0o755); err != nil {
		t.Fatalf("mkdir report dir: %v", err)
	}
	startTime := time.Now()
	for i := 0; i < maxJUnitScanErrors+2; i++ {
		path := filepath.Join(reportDir, fmt.Sprintf("TEST-bad-%02d.xml", i))
		if err := os.WriteFile(path, []byte("<testsuite><broken>"), 0o644); err != nil {
			t.Fatalf("write malformed junit report: %v", err)
		}
	}

	command := gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"--console=plain", "test"},
		ProjectDir: projectDir,
		Source:     gradle.SourceSystem,
	}
	result := runner.Result{
		ExitCode:  1,
		Duration:  time.Second,
		StartTime: startTime,
		RawLogPath: writeTestLog(t, []string{
			"> Task :module:test FAILED",
			"FAILURE: Build failed with an exception.",
			"Execution failed for task ':module:test'.",
			"BUILD FAILED in 1s",
		}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce malformed junit reports: %v", err)
	}
	if summary.JUnitScan == nil {
		t.Fatal("expected junit scan metadata")
	}
	if summary.JUnitScan.ErrorCount != maxJUnitScanErrors+2 || len(summary.JUnitScan.Errors) != maxJUnitScanErrors || !summary.JUnitScan.ErrorsTruncated {
		t.Fatalf("expected bounded error details with totals, got %+v", summary.JUnitScan)
	}
	for _, scanError := range summary.JUnitScan.Errors {
		if strings.HasPrefix(scanError, projectDir) {
			t.Fatalf("expected project-relative scan error path, got %q", scanError)
		}
	}
}

func TestReduceKeepsEnrichmentFieldsOmittedWhenUnavailable(t *testing.T) {
	projectDir := t.TempDir()
	command := gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"--console=plain", "build"},
		ProjectDir: projectDir,
		Source:     gradle.SourceSystem,
	}
	result := runner.Result{
		ExitCode:   1,
		Duration:   time.Second,
		RawLogPath: writeTestLog(t, []string{"BUILD FAILED in 1s"}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce compatibility summary: %v", err)
	}
	encoded, err := json.Marshal(summary)
	if err != nil {
		t.Fatalf("marshal compatibility summary: %v", err)
	}
	var shape map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &shape); err != nil {
		t.Fatalf("decode compatibility summary: %v", err)
	}
	for _, field := range []string{"junit_scan", "artifact_scan"} {
		if _, ok := shape[field]; ok {
			t.Fatalf("expected unavailable enrichment field %q to remain omitted: %s", field, encoded)
		}
	}
}

func TestReduceIgnoresMalformedJUnitXml(t *testing.T) {
	projectDir := t.TempDir()
	reportDir := filepath.Join(projectDir, "module", "build", "test-results", "test")
	if err := os.MkdirAll(reportDir, 0o755); err != nil {
		t.Fatalf("mkdir malformed report dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(reportDir, "TEST-bad.xml"), []byte("<testsuite><broken>"), 0o644); err != nil {
		t.Fatalf("write malformed junit report: %v", err)
	}

	command := gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"--console=plain", "test"},
		ProjectDir: projectDir,
		Source:     gradle.SourceSystem,
	}
	result := runner.Result{
		ExitCode: 1,
		Duration: time.Second,
		RawLogPath: writeTestLog(t, []string{
			"> Task :test FAILED",
			"ExampleTest > works FAILED",
			"FAILURE: Build failed with an exception.",
			"* What went wrong:",
			"Execution failed for task ':test'.",
			"BUILD FAILED in 1s",
		}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce with malformed junit xml: %v", err)
	}

	if !contains(summary.FailedTests, "ExampleTest > works") {
		t.Fatalf("expected console-derived failed test to remain: %v", summary.FailedTests)
	}
}

func TestReduceCapturesJavaSyntaxErrorFromConsole(t *testing.T) {
	command := gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"--console=plain", "compileJava"},
		ProjectDir: "/tmp/project",
		Source:     gradle.SourceSystem,
	}
	result := runner.Result{
		ExitCode: 1,
		Duration: time.Second,
		RawLogPath: writeTestLog(t, []string{
			"> Task :compileJava FAILED",
			"/tmp/project/src/main/java/example/App.java:5: error: ';' expected",
			"        System.out.println(greeting(\"build-brief\"))",
			"                                                   ^",
			"1 error",
			"FAILURE: Build failed with an exception.",
			"* What went wrong:",
			"Execution failed for task ':compileJava'.",
			"> Compilation failed; see the compiler output below.",
			"  /tmp/project/src/main/java/example/App.java:5: error: ';' expected",
			"      System.out.println(greeting(\"build-brief\"))",
			"                                                 ^",
			"  1 error",
			"BUILD FAILED in 300ms",
		}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce compile syntax error log: %v", err)
	}

	if !contains(summary.FailedTasks, ":compileJava") {
		t.Fatalf("expected failed compile task: %v", summary.FailedTasks)
	}
	if !contains(summary.ImportantLines, "/tmp/project/src/main/java/example/App.java:5: error: ';' expected") {
		t.Fatalf("expected syntax error line in important lines: %v", summary.ImportantLines)
	}
	if !contains(summary.ImportantLines, "^") {
		t.Fatalf("expected caret line in important lines: %v", summary.ImportantLines)
	}
}

func TestReduceCapturesJavaSymbolErrorFromConsole(t *testing.T) {
	command := gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"--console=plain", "compileJava"},
		ProjectDir: "/tmp/project",
		Source:     gradle.SourceSystem,
	}
	result := runner.Result{
		ExitCode: 1,
		Duration: time.Second,
		RawLogPath: writeTestLog(t, []string{
			"> Task :compileJava FAILED",
			"/tmp/project/src/main/java/example/App.java:9: error: cannot find symbol",
			"        return missingSymbol(name);",
			"               ^",
			"  symbol:   method missingSymbol(String)",
			"  location: class App",
			"1 error",
			"FAILURE: Build failed with an exception.",
			"* What went wrong:",
			"Execution failed for task ':compileJava'.",
			"> Compilation failed; see the compiler output below.",
			"  /tmp/project/src/main/java/example/App.java:9: error: cannot find symbol",
			"      return missingSymbol(name);",
			"             ^",
			"    symbol:   method missingSymbol(String)",
			"    location: class App",
			"  1 error",
			"BUILD FAILED in 300ms",
		}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce compile symbol error log: %v", err)
	}

	if !contains(summary.ImportantLines, "/tmp/project/src/main/java/example/App.java:9: error: cannot find symbol") {
		t.Fatalf("expected symbol error line in important lines: %v", summary.ImportantLines)
	}
	if !contains(summary.ImportantLines, "symbol:   method missingSymbol(String)") {
		t.Fatalf("expected symbol detail in important lines: %v", summary.ImportantLines)
	}
	if !contains(summary.ImportantLines, "location: class App") {
		t.Fatalf("expected location detail in important lines: %v", summary.ImportantLines)
	}
}

func TestReduceCapturesKotlinSourceErrorFromConsole(t *testing.T) {
	command := gradle.Command{
		Executable: "/tmp/gradlew",
		Args:       []string{"--console=plain", ":shared:embedAndSignAppleFrameworkForXcode"},
		ProjectDir: "/tmp/project",
		Source:     gradle.SourceWrapper,
	}
	result := runner.Result{
		ExitCode: 1,
		Duration: time.Second,
		RawLogPath: writeTestLog(t, []string{
			"> Task :shared-ui:compileKotlinIosSimulatorArm64",
			"/tmp/project/shared-ui/src/commonMain/kotlin/example/SharedNetworkIcon.kt:98:17: error: 'when' expression must be exhaustive. Add the 'Inverted' branch or an 'else' branch.",
			"> Task :shared-ui:compileKotlinIosSimulatorArm64 FAILED",
			"error: Compilation finished with errors",
			"FAILURE: Build failed with an exception.",
			"* What went wrong:",
			"Execution failed for task ':shared-ui:compileKotlinIosSimulatorArm64'.",
			"> Compilation finished with errors",
			"BUILD FAILED in 2s",
		}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce kotlin source error log: %v", err)
	}

	expected := "/tmp/project/shared-ui/src/commonMain/kotlin/example/SharedNetworkIcon.kt:98:17: error: 'when' expression must be exhaustive. Add the 'Inverted' branch or an 'else' branch."
	if !contains(summary.ImportantLines, expected) {
		t.Fatalf("expected kotlin source error line in important lines: %v", summary.ImportantLines)
	}
}

func TestReduceSkipsEnrichmentForPureInformationalInvocation(t *testing.T) {
	projectDir := t.TempDir()
	writeGeneratedFile(t, filepath.Join(projectDir, "app", "build", "libs", "existing.jar"), "jar")
	writeGeneratedFile(t, filepath.Join(projectDir, "app", "build", "test-results", "test", "TEST-example.xml"), `<testsuite><testcase name="passes" classname="example.Test"></testcase></testsuite>`)

	summary, err := Reduce(gradle.Command{
		Executable: "/tmp/gradlew",
		Args:       []string{"--console=plain", ":properties"},
		ProjectDir: projectDir,
		Source:     gradle.SourceWrapper,
	}, runner.Result{
		ExitCode:   0,
		Duration:   time.Second,
		StartTime:  time.Now(),
		RawLogPath: writeTestLog(t, []string{"project property", "BUILD SUCCESSFUL in 1s"}),
	})
	if err != nil {
		t.Fatalf("reduce informational invocation: %v", err)
	}
	if summary.JUnitScan != nil || summary.ArtifactScan != nil || len(summary.Artifacts) != 0 || summary.PassedTestCount != 0 || summary.FailedTestCount != 0 {
		t.Fatalf("expected informational invocation to skip enrichment, got %+v", summary)
	}
	if !contains(summary.ReportLines, "project property") {
		t.Fatalf("expected informational report line preserved, got %+v", summary.ReportLines)
	}
}

func BenchmarkReduceInformationalLargeProject(b *testing.B) {
	projectDir := b.TempDir()
	for i := 0; i < 8192; i++ {
		path := filepath.Join(projectDir, "app", "build", "libs", fmt.Sprintf("artifact-%05d.jar", i))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("jar"), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	logPath := filepath.Join(b.TempDir(), "informational.log")
	if err := os.WriteFile(logPath, []byte("project property\nBUILD SUCCESSFUL in 1s\n"), 0o644); err != nil {
		b.Fatal(err)
	}
	command := gradle.Command{Executable: "/tmp/gradlew", Args: []string{"properties"}, ProjectDir: projectDir, Source: gradle.SourceWrapper}
	result := runner.Result{ExitCode: 0, Duration: time.Second, StartTime: time.Now(), RawLogPath: logPath}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Reduce(command, result); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkReduceLargeLog(b *testing.B) {
	lines := []string{
		"> Task :core:network:compileDebugKotlin UP-TO-DATE",
		"Caching disabled for task ':feature:login:mergeDebugAssets' because:",
		"  Build cache is disabled",
		"Task ':app:processDebugManifest' is not up-to-date because:",
		"file or directory '/workspace/project/app/src/debug/kotlin', not found",
		"Resolve mutations for :app:dexBuilderDebug (Thread[Execution worker Thread 4,5,main]) started.",
		"w: file:///workspace/project/app/src/main/kotlin/com/example/File.kt:12:17 'fun foo(): Unit' is deprecated.",
		"  Input property 'classpath' file /home/ci/.gradle/caches/modules-2/files-2.1/com.example/core/1.0.0/core-1.0.0.jar has been added.",
	}
	logPath := filepath.Join(b.TempDir(), "large.log")
	content := strings.Repeat(strings.Join(lines, "\n")+"\n", 5000) + "BUILD SUCCESSFUL in 1s\n"
	if err := os.WriteFile(logPath, []byte(content), 0o644); err != nil {
		b.Fatal(err)
	}
	command := gradle.Command{Executable: "/tmp/gradlew", Args: []string{"build"}, ProjectDir: b.TempDir(), Source: gradle.SourceWrapper}
	b.SetBytes(int64(len(content)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Reduce(command, runner.Result{RawLogPath: logPath}); err != nil {
			b.Fatal(err)
		}
	}
}

func TestReduceObservesHintsForEveryArtifactExtension(t *testing.T) {
	t.Parallel()

	extensions := []string{
		"apk", "aab", "aar", "jar", "war", "ear", "zip", "tgz", "tar", "tar.gz",
		"framework", "xcframework", "klib", "kexe", "JAR", "XCFramework",
	}
	lines := make([]string, 0, len(extensions))
	for i, extension := range extensions {
		lines = append(lines, fmt.Sprintf("v1.2 wrote custom/out%d/app.%s", i, extension))
	}
	summary, err := Reduce(
		gradle.Command{Executable: "/tmp/gradlew", Args: []string{"build"}, ProjectDir: t.TempDir(), Source: gradle.SourceWrapper},
		runner.Result{RawLogPath: writeTestLog(t, lines)},
	)
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if summary.ArtifactHintScan == nil || summary.ArtifactHintScan.Observed != len(extensions) {
		t.Fatalf("expected %d observed hints, got %+v", len(extensions), summary.ArtifactHintScan)
	}
}

func TestReducePreservesInformationalReportOutput(t *testing.T) {
	command := gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"--console=plain", "-p", "smoke/projects/jvm-junit", ":tasks", "--all"},
		ProjectDir: "/tmp/project",
		Source:     gradle.SourceSystem,
	}
	result := runner.Result{
		ExitCode: 0,
		Duration: time.Second,
		RawLogPath: writeTestLog(t, []string{
			"> Task :tasks",
			"",
			"------------------------------------------------------------",
			"Tasks runnable from root project 'jvm-junit-smoke'",
			"------------------------------------------------------------",
			"",
			"Build tasks",
			"-----------",
			"assemble - Assembles the outputs of this project.",
			"BUILD SUCCESSFUL in 1s",
			"1 actionable task: 1 executed",
			"Configuration cache entry stored.",
			"Consider enabling configuration cache to speed up this build: https://docs.gradle.org/9.5.1/userguide/configuration_cache_enabling.html",
		}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce informational report: %v", err)
	}

	for _, expected := range []string{
		"> Task :tasks",
		"Tasks runnable from root project 'jvm-junit-smoke'",
		"Build tasks",
		"assemble - Assembles the outputs of this project.",
	} {
		if !contains(summary.ReportLines, expected) {
			t.Fatalf("expected report line %q in %v", expected, summary.ReportLines)
		}
	}
	for _, unexpected := range []string{
		"BUILD SUCCESSFUL in 1s",
		"1 actionable task: 1 executed",
		"Configuration cache entry stored.",
		"Consider enabling configuration cache to speed up this build: https://docs.gradle.org/9.5.1/userguide/configuration_cache_enabling.html",
	} {
		if contains(summary.ReportLines, unexpected) {
			t.Fatalf("did not expect report line %q in %v", unexpected, summary.ReportLines)
		}
	}
}

func TestReduceHighlightsGeneratedOutputLocations(t *testing.T) {
	command := gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"--console=plain", "captureComposePreviews"},
		ProjectDir: "/tmp/project",
		Source:     gradle.SourceSystem,
	}
	result := runner.Result{
		ExitCode: 0,
		Duration: time.Second,
		RawLogPath: writeTestLog(t, []string{
			"AgentPreview snapshots written to: /tmp/project/build/agentPreviewSnapshots",
			"AgentPreview report written to: /tmp/project/build/agentPreviewReports/capture-report.json",
			"BUILD SUCCESSFUL in 1s",
		}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce generated output locations: %v", err)
	}

	for _, expected := range []string{
		"AgentPreview snapshots written to: /tmp/project/build/agentPreviewSnapshots",
		"AgentPreview report written to: /tmp/project/build/agentPreviewReports/capture-report.json",
	} {
		if !contains(summary.ImportantLines, expected) {
			t.Fatalf("expected generated output highlight %q in %v", expected, summary.ImportantLines)
		}
	}
}

func TestReduceRetainsArtifactTruncationWhenWarningsAreSaturated(t *testing.T) {
	projectDir := t.TempDir()
	startTime := time.Now()
	for i := 0; i < 21; i++ {
		writeGeneratedFile(t, filepath.Join(projectDir, "app", "build", "libs", fmt.Sprintf("artifact-%03d.jar", i)), "jar")
	}
	lines := make([]string, 0, 10)
	for i := 0; i < maxWarnings; i++ {
		lines = append(lines, fmt.Sprintf("warning: existing warning %02d", i))
	}
	lines = append(lines, "BUILD SUCCESSFUL in 1s")

	command := gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"--console=plain", "build"},
		ProjectDir: projectDir,
		Source:     gradle.SourceSystem,
	}
	result := runner.Result{
		ExitCode:   0,
		Duration:   time.Second,
		StartTime:  startTime,
		RawLogPath: writeTestLog(t, lines),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce saturated-warning build: %v", err)
	}
	if summary.WarningCount != maxWarnings || len(summary.Warnings) != maxWarnings {
		t.Fatalf("expected warning cap with total count, got count=%d warnings=%v", summary.WarningCount, summary.Warnings)
	}
	if summary.ArtifactScan == nil || !summary.ArtifactScan.Truncated {
		t.Fatalf("expected artifact truncation metadata despite warning cap, got %+v", summary.ArtifactScan)
	}
	if summary.Reducer == nil || !summary.Reducer.Partial {
		t.Fatalf("expected artifact truncation to mark reducer partial, got %+v", summary.Reducer)
	}
	for _, field := range []string{"artifacts", "artifact_scan", "generated_class_file_count", "generated_codegen_file_count"} {
		if !contains(summary.Reducer.PartialFields, field) {
			t.Fatalf("expected artifact truncation to mark %q partial, got %+v", field, summary.Reducer.PartialFields)
		}
	}
}

func TestFinishReducerMetadataMarksArtifactScanErrorsPartial(t *testing.T) {
	collector := func() *boundedStringCollector {
		return newBoundedStringCollector(1, 1, false)
	}
	metadata := finishReducerMetadata(
		nil,
		Summary{ArtifactScan: &ArtifactScanMetadata{ErrorCount: 1}},
		collector(), false, false, 0, 0, 0,
		collector(), collector(), collector(), collector(), newBuildScanURLCollector(1, 1), collector(), collector(), nil,
	)
	if metadata == nil || !metadata.Partial {
		t.Fatalf("expected artifact scan error to mark reducer partial, got %+v", metadata)
	}
	for _, field := range []string{"artifacts", "artifact_scan", "generated_class_file_count", "generated_codegen_file_count"} {
		if !contains(metadata.PartialFields, field) {
			t.Fatalf("expected artifact scan error to mark %q partial, got %+v", field, metadata.PartialFields)
		}
	}
}

func TestReduceDoesNotDoubleCountEvictedStandardRootHint(t *testing.T) {
	projectDir := t.TempDir()
	snapshot := artifacts.Capture(projectDir)
	startTime := time.Now()
	for i := 0; i < 21; i++ {
		writeGeneratedFile(t, filepath.Join(projectDir, "app", "build", "libs", fmt.Sprintf("artifact-%03d.jar", i)), "jar")
	}

	command := gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"--console=plain", "build"},
		ProjectDir: projectDir,
		Source:     gradle.SourceSystem,
	}
	result := runner.Result{
		ExitCode:         0,
		Duration:         time.Second,
		StartTime:        startTime,
		ArtifactSnapshot: snapshot,
		RawLogPath: writeTestLog(t, []string{
			"Generated output: ./app/build/libs/artifact-020.jar",
			"BUILD SUCCESSFUL in 1s",
		}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce repeated standard-root hint: %v", err)
	}
	if summary.ArtifactScan == nil || summary.ArtifactScan.Discovered != 21 || summary.ArtifactScan.Reported != 20 || summary.ArtifactScan.Skipped != 1 {
		t.Fatalf("expected 21 unique artifacts despite repeated standard-root hint, got %+v", summary.ArtifactScan)
	}
}

func TestRejectedFrameworkHintIsOmitted(t *testing.T) {
	hints := newArtifactHintCollector()
	hints.add("custom-output/Kit.xcframework/../sibling.jar")
	got := hints.finish()
	if got == nil || got.Observed != 1 || got.Retained != 0 || got.Omitted != 1 || !got.Truncated {
		t.Fatalf("rejected path must be counted only as omitted: %+v", got)
	}
}

func TestReduceReportsBoundedArtifactHintRetention(t *testing.T) {
	projectDir := t.TempDir()
	const hintCount = 10_000
	lines := make([]string, 0, hintCount+1)
	for i := 0; i < hintCount; i++ {
		lines = append(lines, fmt.Sprintf("Generated output: ./custom-output/artifact-%06d.jar", i))
	}
	lines = append(lines, "BUILD SUCCESSFUL in 1s")

	command := gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"--console=plain", "build"},
		ProjectDir: projectDir,
		Source:     gradle.SourceSystem,
	}
	result := runner.Result{
		ExitCode:   0,
		Duration:   time.Second,
		StartTime:  time.Now(),
		RawLogPath: writeTestLog(t, lines),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce many artifact hints: %v", err)
	}

	encoded, err := json.Marshal(summary)
	if err != nil {
		t.Fatalf("marshal hint metadata: %v", err)
	}
	var shape struct {
		ArtifactHintScan *struct {
			Observed      int  `json:"observed"`
			Retained      int  `json:"retained"`
			Omitted       int  `json:"omitted"`
			RetainedBytes int  `json:"retained_bytes"`
			Truncated     bool `json:"truncated"`
		} `json:"artifact_hint_scan"`
	}
	if err := json.Unmarshal(encoded, &shape); err != nil {
		t.Fatalf("decode hint metadata: %v", err)
	}
	if shape.ArtifactHintScan == nil {
		t.Fatalf("expected bounded artifact hint metadata, got %s", encoded)
	}
	if shape.ArtifactHintScan.Observed != hintCount || shape.ArtifactHintScan.Retained == 0 || shape.ArtifactHintScan.Omitted != hintCount-shape.ArtifactHintScan.Retained || !shape.ArtifactHintScan.Truncated {
		t.Fatalf("unexpected artifact hint completeness metadata: %+v", shape.ArtifactHintScan)
	}
	if shape.ArtifactHintScan.Retained > 64 || shape.ArtifactHintScan.RetainedBytes > 64*1024 {
		t.Fatalf("artifact hint retention exceeded bounds: %+v", shape.ArtifactHintScan)
	}
}

func TestReduceSurfacesQuotedArtifactsAndKeepsHintMetadataTruthful(t *testing.T) {
	projectDir := t.TempDir()
	startTime := time.Now()
	firstPath := filepath.Join(projectDir, "custom output", "first.jar")
	secondPath := filepath.Join(projectDir, "custom output", "second.apk")
	writeGeneratedFile(t, firstPath, "jar")
	writeGeneratedFile(t, secondPath, "apk")

	command := gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"--console=plain", "build"},
		ProjectDir: projectDir,
		Source:     gradle.SourceSystem,
	}
	result := runner.Result{
		ExitCode:   0,
		Duration:   time.Second,
		StartTime:  startTime,
		RawLogPath: writeTestLog(t, []string{`Artifacts: './custom output/first.jar ./custom output/second.apk'`, "BUILD SUCCESSFUL in 1s"}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce quoted artifacts: %v", err)
	}
	if summary.ArtifactHintScan == nil || summary.ArtifactHintScan.Observed != 2 || summary.ArtifactHintScan.Retained != 2 || summary.ArtifactHintScan.Omitted != 0 || summary.ArtifactHintScan.Truncated {
		t.Fatalf("expected truthful quoted hint metadata, got %+v", summary.ArtifactHintScan)
	}
	if !containsArtifact(summary.Artifacts, "JAR", "custom output/first.jar") || !containsArtifact(summary.Artifacts, "APK", "custom output/second.apk") {
		t.Fatalf("expected both quoted artifacts, got %+v", summary.Artifacts)
	}
}

func TestReduceBoundsOneLineArtifactHintExtractionAndKeepsPriority(t *testing.T) {
	projectDir := t.TempDir()
	apkPath := filepath.Join(projectDir, "custom-output", "late-release.apk")
	writeGeneratedFile(t, apkPath, "apk")

	const hintCount = 10_000
	var line strings.Builder
	line.Grow(hintCount * 40)
	for i := 0; i < hintCount; i++ {
		if i > 0 {
			line.WriteByte(' ')
		}
		fmt.Fprintf(&line, "./custom-output/artifact-%06d.jar", i)
	}
	line.WriteString(" ./custom-output/late-release.apk")

	command := gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"--console=plain", "build"},
		ProjectDir: projectDir,
		Source:     gradle.SourceSystem,
	}
	result := runner.Result{
		ExitCode:   0,
		Duration:   time.Second,
		StartTime:  time.Now(),
		RawLogPath: writeTestLog(t, []string{line.String(), "BUILD SUCCESSFUL in 1s"}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce one-line many artifact hints: %v", err)
	}
	if summary.ArtifactHintScan == nil {
		t.Fatal("expected one-line hint metadata")
	}
	if summary.ArtifactHintScan.Observed != hintCount+1 {
		t.Fatalf("expected exact streamed hint count, got %+v", summary.ArtifactHintScan)
	}
	if summary.ArtifactHintScan.Retained == 0 || summary.ArtifactHintScan.Retained > maxArtifactHints || summary.ArtifactHintScan.RetainedBytes > maxArtifactHintBytes {
		t.Fatalf("hint retention exceeded bounds: %+v", summary.ArtifactHintScan)
	}
	if summary.ArtifactHintScan.Omitted != summary.ArtifactHintScan.Observed-summary.ArtifactHintScan.Retained || !summary.ArtifactHintScan.Truncated {
		t.Fatalf("expected truthful truncation metadata, got %+v", summary.ArtifactHintScan)
	}
	if !containsArtifact(summary.Artifacts, "APK", "custom-output/late-release.apk") {
		t.Fatalf("expected late high-priority apk to survive hint retention, got %+v", summary.Artifacts)
	}
}

func TestReduceFindsGeneratedArtifactsAndOmittedCompilationOutputs(t *testing.T) {
	projectDir := t.TempDir()
	staleArtifact := filepath.Join(projectDir, "legacy", "build", "libs", "legacy.jar")
	writeGeneratedFile(t, staleArtifact, "stale")
	snapshot := artifacts.Capture(projectDir)
	startTime := time.Now()

	writeGeneratedFile(t, filepath.Join(projectDir, "androidApp", "build", "outputs", "apk", "debug", "androidApp-debug.apk"), "apk")
	writeGeneratedFile(t, filepath.Join(projectDir, "shared", "build", "outputs", "aar", "shared-release.aar"), "aar")
	writeGeneratedFile(t, filepath.Join(projectDir, "server", "build", "libs", "server.jar"), "jar")
	writeGeneratedFile(t, filepath.Join(projectDir, "cli", "build", "distributions", "cli.zip"), "zip")
	writeGeneratedFile(t, filepath.Join(projectDir, "core", "build", "classes", "kotlin", "main", "Example.class"), "class")
	writeGeneratedFile(t, filepath.Join(projectDir, "core", "build", "generated", "ksp", "main", "kotlin", "Generated.kt"), "generated")

	command := gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"--console=plain", "build"},
		ProjectDir: projectDir,
		Source:     gradle.SourceSystem,
	}
	result := runner.Result{
		ExitCode:         0,
		Duration:         5 * time.Second,
		StartTime:        startTime,
		ArtifactSnapshot: snapshot,
		RawLogPath:       writeTestLog(t, []string{"BUILD SUCCESSFUL in 5s"}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce success with artifacts: %v", err)
	}

	if !containsArtifact(summary.Artifacts, "APK", "androidApp/build/outputs/apk/debug/androidApp-debug.apk") {
		t.Fatalf("expected apk artifact in summary: %+v", summary.Artifacts)
	}
	if !containsArtifact(summary.Artifacts, "AAR", "shared/build/outputs/aar/shared-release.aar") {
		t.Fatalf("expected aar artifact in summary: %+v", summary.Artifacts)
	}
	if !containsArtifact(summary.Artifacts, "JAR", "server/build/libs/server.jar") {
		t.Fatalf("expected jar artifact in summary: %+v", summary.Artifacts)
	}
	if !containsArtifact(summary.Artifacts, "ZIP", "cli/build/distributions/cli.zip") {
		t.Fatalf("expected zip artifact in summary: %+v", summary.Artifacts)
	}
	if containsArtifact(summary.Artifacts, "JAR", "legacy/build/libs/legacy.jar") {
		t.Fatalf("did not expect stale artifact in summary: %+v", summary.Artifacts)
	}
	if summary.GeneratedClassFileCount != 1 {
		t.Fatalf("expected 1 generated class file, got %d", summary.GeneratedClassFileCount)
	}
	if summary.GeneratedCodegenFileCount != 1 {
		t.Fatalf("expected 1 generated codegen file, got %d", summary.GeneratedCodegenFileCount)
	}
	if summary.ArtifactScan == nil {
		t.Fatal("expected artifact scan metadata")
	}
	if summary.ArtifactScan.Discovered != 4 || summary.ArtifactScan.Reported != 4 || summary.ArtifactScan.Skipped != 0 {
		t.Fatalf("unexpected artifact scan metadata: %+v", summary.ArtifactScan)
	}
}

func TestReduceFindsKMPArtifactsAndVerifiedLogHints(t *testing.T) {
	projectDir := t.TempDir()
	snapshot := artifacts.Capture(projectDir)
	startTime := time.Now()

	writeGeneratedFile(t, filepath.Join(projectDir, "shared", "build", "bin", "iosSimulatorArm64", "releaseFramework", "Shared.framework", "Shared"), "framework-binary")
	writeGeneratedFile(t, filepath.Join(projectDir, "shared", "build", "XCFrameworks", "release", "Shared.xcframework", "ios-arm64", "Shared.framework", "Shared"), "xcframework-binary")
	writeGeneratedFile(t, filepath.Join(projectDir, "shared", "build", "bin", "linuxX64", "releaseExecutable", "app.kexe"), "kexe")
	writeGeneratedFile(t, filepath.Join(projectDir, "shared", "build", "bin", "iosArm64", "releaseLibrary", "shared.klib"), "klib")
	customFramework := filepath.Join(projectDir, "custom-output", "Fancy.xcframework", "ios-arm64", "Fancy.framework", "Fancy")
	writeGeneratedFile(t, customFramework, "custom-xcframework")

	command := gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"--console=plain", "assemble"},
		ProjectDir: projectDir,
		Source:     gradle.SourceSystem,
	}
	result := runner.Result{
		ExitCode:         0,
		Duration:         7 * time.Second,
		StartTime:        startTime,
		ArtifactSnapshot: snapshot,
		RawLogPath: writeTestLog(t, []string{
			"Shared framework generated successfully at " + filepath.Join(projectDir, "custom-output", "Fancy.xcframework"),
			"BUILD SUCCESSFUL in 7s",
		}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce kmp artifacts: %v", err)
	}

	for _, expected := range []struct {
		kind string
		path string
	}{
		{kind: "FRAMEWORK", path: "shared/build/bin/iosSimulatorArm64/releaseFramework/Shared.framework"},
		{kind: "XCFRAMEWORK", path: "shared/build/XCFrameworks/release/Shared.xcframework"},
		{kind: "KEXE", path: "shared/build/bin/linuxX64/releaseExecutable/app.kexe"},
		{kind: "KLIB", path: "shared/build/bin/iosArm64/releaseLibrary/shared.klib"},
		{kind: "XCFRAMEWORK", path: "custom-output/Fancy.xcframework"},
	} {
		if !containsArtifact(summary.Artifacts, expected.kind, expected.path) {
			t.Fatalf("expected %s artifact %q in %+v", expected.kind, expected.path, summary.Artifacts)
		}
	}
}

func TestReduceSanitizesSensitiveCommandArguments(t *testing.T) {
	command := gradle.Command{
		Executable: "/tmp/gradlew",
		Args: []string{
			"--console=plain",
			"test",
			"-P", "split.project=split-project-secret",
			"-D", "split.system=split-system-secret",
			"-Pjoined.project=joined-project-secret",
			"-Djoined.system=joined-system-secret",
			"--project-prop", "long.project=long-project-secret",
			"--system-prop", "long.system=long-system-secret",
			"--project-prop=equals.project=equals-project-secret",
			"--system-prop=equals.system=equals-system-secret",
			"--tests", "com.example.SafeTest",
		},
		ProjectDir: "/tmp/project",
		Source:     gradle.SourceWrapper,
	}
	result := runner.Result{
		ExitCode:   0,
		Duration:   time.Second,
		RawLogPath: writeTestLog(t, []string{"BUILD SUCCESSFUL in 1s"}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce command summary: %v", err)
	}

	encoded, err := json.Marshal(summary)
	if err != nil {
		t.Fatalf("marshal summary: %v", err)
	}
	text := string(encoded)
	for _, secret := range []string{
		"split-project-secret",
		"split-system-secret",
		"joined-project-secret",
		"joined-system-secret",
		"long-project-secret",
		"long-system-secret",
		"equals-project-secret",
		"equals-system-secret",
	} {
		if strings.Contains(text, secret) {
			t.Fatalf("structured summary leaked %q: %s", secret, text)
		}
	}
	for _, safe := range []string{"test", "--tests", "com.example.SafeTest"} {
		if !strings.Contains(text, safe) {
			t.Fatalf("structured summary lost safe argument %q: %s", safe, text)
		}
	}
}

func TestReduceClassifiesFullSanitizedCommandAfterBoundedEcho(t *testing.T) {
	args := make([]string, 0, maxCommandArgs+1)
	for i := 0; i < maxCommandArgs; i++ {
		args = append(args, "--stacktrace")
	}
	args = append(args, "tasks")

	summary, err := Reduce(gradle.Command{
		Executable: "/tmp/gradle",
		Args:       args,
		ProjectDir: t.TempDir(),
		Source:     gradle.SourceSystem,
	}, runner.Result{
		ExitCode:   0,
		Duration:   time.Second,
		RawLogPath: writeTestLog(t, []string{"task report line", "BUILD SUCCESSFUL in 1s"}),
	})
	if err != nil {
		t.Fatalf("reduce bounded informational command: %v", err)
	}
	if len(summary.Command) != maxCommandArgs+1 {
		t.Fatalf("expected bounded command echo, got %d entries", len(summary.Command))
	}
	if !contains(summary.ReportLines, "task report line") {
		t.Fatalf("expected full sanitized args to classify informational task, got %v", summary.ReportLines)
	}
}

func TestReducePreservesGeneratedScanIncompletenessAcrossWarmFallback(t *testing.T) {
	projectDir := t.TempDir()
	path := filepath.Join(projectDir, "app", "build", "libs", "app.jar")
	writeGeneratedFile(t, path, "jar")
	snapshot := artifacts.Capture(projectDir)
	snapshot.Metadata.ArtifactEntries.Truncated = true

	summary, err := Reduce(gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"assemble"},
		ProjectDir: projectDir,
		Source:     gradle.SourceSystem,
	}, runner.Result{
		ExitCode:         0,
		Duration:         time.Second,
		StartTime:        time.Now(),
		ArtifactSnapshot: snapshot,
		RawLogPath:       writeTestLog(t, []string{"BUILD SUCCESSFUL in 1s"}),
	})
	if err != nil {
		t.Fatalf("reduce incomplete generated warm fallback: %v", err)
	}
	if !containsArtifact(summary.Artifacts, "JAR", "app/build/libs/app.jar") {
		t.Fatalf("expected warm fallback artifact, got %+v", summary.Artifacts)
	}
	if summary.ArtifactScan == nil || !summary.ArtifactScan.SnapshotTruncated || !summary.ArtifactScan.Truncated {
		t.Fatalf("expected generated scan incompleteness to survive fallback, got %+v", summary.ArtifactScan)
	}
}

func TestReduceMarksTruncatedArtifactHintsPartial(t *testing.T) {
	projectDir := t.TempDir()
	lines := make([]string, 0, maxArtifactHints+2)
	for i := 0; i < maxArtifactHints+1; i++ {
		lines = append(lines, fmt.Sprintf("output: ./custom/artifact-%03d.jar", i))
	}
	lines = append(lines, "BUILD SUCCESSFUL in 1s")

	summary, err := Reduce(gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"build"},
		ProjectDir: projectDir,
		Source:     gradle.SourceSystem,
	}, runner.Result{ExitCode: 0, Duration: time.Second, StartTime: time.Now(), RawLogPath: writeTestLog(t, lines)})
	if err != nil {
		t.Fatalf("reduce truncated hints: %v", err)
	}
	if summary.ArtifactHintScan == nil || !summary.ArtifactHintScan.Truncated || summary.Reducer == nil {
		t.Fatalf("expected truncated hint completeness metadata, got hints=%+v reducer=%+v", summary.ArtifactHintScan, summary.Reducer)
	}
	for _, field := range []string{"artifact_hint_scan", "artifacts"} {
		if !contains(summary.Reducer.PartialFields, field) {
			t.Fatalf("expected %q partial, got %+v", field, summary.Reducer.PartialFields)
		}
	}
}

func TestReduceWarmFallbackUsesUnscopedArtifactsForRemappedProject(t *testing.T) {
	projectDir := t.TempDir()
	writeGeneratedFile(t, filepath.Join(projectDir, "remapped", "android", "build", "outputs", "apk", "debug", "app.apk"), "apk")
	snapshot := artifacts.Capture(projectDir)

	summary, err := Reduce(gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{":app:assembleDebug"},
		ProjectDir: projectDir,
		Source:     gradle.SourceSystem,
	}, runner.Result{ExitCode: 0, Duration: time.Second, StartTime: time.Now(), ArtifactSnapshot: snapshot, RawLogPath: writeTestLog(t, []string{"BUILD SUCCESSFUL in 1s"})})
	if err != nil {
		t.Fatalf("reduce remapped warm fallback: %v", err)
	}
	if !containsArtifact(summary.Artifacts, "APK", "remapped/android/build/outputs/apk/debug/app.apk") {
		t.Fatalf("expected explicit unscoped fallback for remapped project, got %+v", summary.Artifacts)
	}
}

func TestReduceCustomRegexRetainsUniqueMatchAfterEarlyDuplicates(t *testing.T) {
	line := strings.Repeat("duplicate ", maxCustomMatchLines+1) + "late-unique"
	summary, err := ReduceWithOptions(gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"build"},
		ProjectDir: t.TempDir(),
		Source:     gradle.SourceSystem,
	}, runner.Result{ExitCode: 0, Duration: time.Second, RawLogPath: writeTestLog(t, []string{line, "BUILD SUCCESSFUL in 1s"})}, Options{
		CustomMatches: []CustomMatchRule{{Name: "tokens", Pattern: regexp.MustCompile(`duplicate|late-unique`)}},
	})
	if err != nil {
		t.Fatalf("reduce duplicate custom matches: %v", err)
	}
	if !contains(summary.CustomMatches[0].Matches, "late-unique") {
		t.Fatalf("expected later unique custom match, got %+v", summary.CustomMatches)
	}
}

func TestReduceRawInputPartialMarksJUnitDerivedFieldsPartial(t *testing.T) {
	summary, err := Reduce(gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"test"},
		ProjectDir: t.TempDir(),
		Source:     gradle.SourceSystem,
	}, runner.Result{ExitCode: 0, Duration: time.Second, RawLogPath: writeTestLog(t, []string{strings.Repeat("x", maxReducerLineBytes+1), "BUILD SUCCESSFUL in 1s"})})
	if err != nil {
		t.Fatalf("reduce partial raw input: %v", err)
	}
	if summary.Reducer == nil {
		t.Fatal("expected partial reducer metadata")
	}
	for _, field := range []string{"junit_scan", "passed_test_count", "failed_test_count"} {
		if !contains(summary.Reducer.PartialFields, field) {
			t.Fatalf("expected %q partial, got %+v", field, summary.Reducer.PartialFields)
		}
	}
}

func writeTestLog(t *testing.T, lines []string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "build-brief.log")
	content := strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write test log: %v", err)
	}

	return path
}

func writeGeneratedFile(t *testing.T, path, content string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir generated file dir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write generated file: %v", err)
	}
}

func containsArtifact(artifacts []Artifact, kind, path string) bool {
	for _, artifact := range artifacts {
		if artifact.Kind == kind && artifact.Path == path {
			return true
		}
	}
	return false
}

func TestReduceConfigCacheStatus(t *testing.T) {
	for _, tc := range []struct {
		name   string
		line   string
		status string
	}{
		// Status lines mirror Gradle's ConfigurationCacheProblems.kt beforeComplete handler.
		{"reused", "Configuration cache entry reused.", "reused"},
		{"reused-with-problems", "Configuration cache entry reused with 3 problems.", "reused"},
		{"stored", "Configuration cache entry stored.", "stored"},
		{"stored-with-problems", "Configuration cache entry stored with 2 problems.", "stored"},
		{"updated", "Configuration cache entry updated for 1 project, 2 up-to-date.", "updated"},
		{"updated-with-problems", "Configuration cache entry updated for 1 project with 2 problems, 3 up-to-date.", "updated"},
		{"discarded-with-problem", "Configuration cache entry discarded with 1 problem.", "discarded"},
		{"discarded-too-many", "Configuration cache entry discarded with too many problems (512).", "discarded"},
		{"discarded-serialization", "Configuration cache entry discarded due to serialization error.", "discarded"},
		{"discarded", "Configuration cache entry discarded.", "discarded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			command := gradle.Command{
				Executable: "/tmp/gradlew",
				Args:       []string{"assemble"},
				ProjectDir: "/tmp/project",
				Source:     gradle.SourceWrapper,
			}
			result := runner.Result{
				ExitCode: 0,
				Duration: 2 * time.Second,
				RawLogPath: writeTestLog(t, []string{
					tc.line,
					"BUILD SUCCESSFUL in 2s",
				}),
			}
			summary, err := Reduce(command, result)
			if err != nil {
				t.Fatalf("reduce: %v", err)
			}
			if summary.ConfigCacheStatus != tc.status {
				t.Fatalf("expected status %q, got %q", tc.status, summary.ConfigCacheStatus)
			}
		})
	}
}

func TestReduceConfigCacheProblems(t *testing.T) {
	command := gradle.Command{
		Executable: "/tmp/gradlew",
		Args:       []string{"assemble"},
		ProjectDir: "/tmp/project",
		Source:     gradle.SourceWrapper,
	}
	// Real Gradle 9.x configuration-cache output: a summary line, problem entries with
	// varied location prefixes (Build file / Settings file / Script), indented per-problem
	// doc-hint lines that must NOT be captured as problems, and the report URL.
	result := runner.Result{
		ExitCode: 0,
		Duration: 4 * time.Second,
		RawLogPath: writeTestLog(t, []string{
			"> Task :app:compileDebugKotlin",
			"3 problems were found storing the configuration cache.",
			"- Build file 'build.gradle': line 3: external process started 'git --version'",
			"  See https://docs.gradle.org/9.5.1/userguide/configuration_cache.html#config_cache:requirements:external_processes",
			"- Settings file 'settings.gradle': line 5: external process started 'uname -a'",
			"  See https://docs.gradle.org/9.5.1/userguide/configuration_cache.html#config_cache:requirements:external_processes",
			"- Script 'gradle/scripts/build-logic.gradle': line 8: external process started 'sw_vers'",
			"See the complete report at file:///tmp/project/build/reports/configuration-cache/abc123/configuration-cache-report.html",
			"BUILD SUCCESSFUL in 4s",
		}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce config cache log: %v", err)
	}

	expected := []string{
		"3 problems were found storing the configuration cache.",
		"Build file 'build.gradle': line 3: external process started 'git --version'",
		"Settings file 'settings.gradle': line 5: external process started 'uname -a'",
		"Script 'gradle/scripts/build-logic.gradle': line 8: external process started 'sw_vers'",
	}
	if len(summary.ConfigCacheProblems) != len(expected) {
		t.Fatalf("expected %d config cache problems, got %d: %v", len(expected), len(summary.ConfigCacheProblems), summary.ConfigCacheProblems)
	}
	for i, want := range expected {
		if summary.ConfigCacheProblems[i] != want {
			t.Fatalf("unexpected config cache problem %d: got %q, want %q", i, summary.ConfigCacheProblems[i], want)
		}
	}
	for _, problem := range summary.ConfigCacheProblems {
		if strings.HasPrefix(problem, "See https://docs.gradle.org") {
			t.Fatalf("doc-hint line should not be captured as a problem: %q", problem)
		}
	}
	if summary.ConfigCacheReportURL != "file:///tmp/project/build/reports/configuration-cache/abc123/configuration-cache-report.html" {
		t.Fatalf("unexpected report URL: %q", summary.ConfigCacheReportURL)
	}
}

func TestReduceConfigCacheUpdatingSummaryAndTaskProblem(t *testing.T) {
	command := gradle.Command{
		Executable: "/tmp/gradlew",
		Args:       []string{"someTask"},
		ProjectDir: "/tmp/project",
		Source:     gradle.SourceWrapper,
	}
	// Partial/incremental reuse: Gradle emits an "updating" summary header and a Kotlin-style
	// "- Task `:x` of type `Y`:" problem line (backticks, not quotes). Gradle identifies problem
	// lines with "- (.*)", which our "- " prefix check mirrors.
	result := runner.Result{
		ExitCode: 0,
		Duration: 3 * time.Second,
		RawLogPath: writeTestLog(t, []string{
			"> Task :someTask",
			"1 problem was found updating the configuration cache.",
			"- Task `:someTask` of type `org.gradle.api.DefaultTask`: invocation of 'Task.project' at execution time is unsupported with the configuration cache.",
			"  See https://docs.gradle.org/9.5.1/userguide/configuration_cache_requirements.html#config_cache:requirements:use_project_during_execution",
			"See the complete report at file:///tmp/project/build/reports/configuration-cache/ghi789/configuration-cache-report.html",
			"Configuration cache entry updated for 1 project, 2 up-to-date.",
			"BUILD SUCCESSFUL in 3s",
		}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce updating config cache log: %v", err)
	}

	if summary.ConfigCacheStatus != "updated" {
		t.Fatalf("expected updated status, got %q", summary.ConfigCacheStatus)
	}
	expected := []string{
		"1 problem was found updating the configuration cache.",
		"Task `:someTask` of type `org.gradle.api.DefaultTask`: invocation of 'Task.project' at execution time is unsupported with the configuration cache.",
	}
	if len(summary.ConfigCacheProblems) != len(expected) {
		t.Fatalf("expected %d config cache problems, got %d: %v", len(expected), len(summary.ConfigCacheProblems), summary.ConfigCacheProblems)
	}
	for i, want := range expected {
		if summary.ConfigCacheProblems[i] != want {
			t.Fatalf("unexpected config cache problem %d: got %q, want %q", i, summary.ConfigCacheProblems[i], want)
		}
	}
}

func TestReduceConfigCacheSingularProblemAndDiscardedStatus(t *testing.T) {
	command := gradle.Command{
		Executable: "/tmp/gradlew",
		Args:       []string{"assemble"},
		ProjectDir: "/tmp/project",
		Source:     gradle.SourceWrapper,
	}
	result := runner.Result{
		ExitCode: 1,
		Duration: 2 * time.Second,
		RawLogPath: writeTestLog(t, []string{
			"1 problem was found storing the configuration cache.",
			"- Build file 'build.gradle': line 3: external process started 'git --version'",
			"  See https://docs.gradle.org/9.5.1/userguide/configuration_cache.html#config_cache:requirements:external_processes",
			"See the complete report at file:///tmp/project/build/reports/configuration-cache/def456/configuration-cache-report.html",
			"Configuration cache entry discarded with 1 problem.",
			"BUILD FAILED in 2s",
		}),
	}

	summary, err := Reduce(command, result)
	if err != nil {
		t.Fatalf("reduce singular config cache log: %v", err)
	}

	if summary.ConfigCacheStatus != "discarded" {
		t.Fatalf("expected discarded status, got %q", summary.ConfigCacheStatus)
	}
	expected := []string{
		"1 problem was found storing the configuration cache.",
		"Build file 'build.gradle': line 3: external process started 'git --version'",
	}
	if len(summary.ConfigCacheProblems) != len(expected) {
		t.Fatalf("expected %d config cache problems, got %d: %v", len(expected), len(summary.ConfigCacheProblems), summary.ConfigCacheProblems)
	}
	for i, want := range expected {
		if summary.ConfigCacheProblems[i] != want {
			t.Fatalf("unexpected config cache problem %d: got %q, want %q", i, summary.ConfigCacheProblems[i], want)
		}
	}
	if summary.ConfigCacheReportURL != "file:///tmp/project/build/reports/configuration-cache/def456/configuration-cache-report.html" {
		t.Fatalf("unexpected report URL: %q", summary.ConfigCacheReportURL)
	}
}

func TestReduceBoundsSummaryCollectionsByCountAndBytes(t *testing.T) {
	projectDir := t.TempDir()
	lines := make([]string, 0, maxReportLines+maxFailedTasks+maxFailedTests+maxBuildScanURLs+8)
	for i := 0; i < maxReportLines+10; i++ {
		lines = append(lines, fmt.Sprintf("report line %03d", i))
	}
	for i := 0; i < maxFailedTasks+10; i++ {
		lines = append(lines, fmt.Sprintf("> Task :task-%03d FAILED", i))
	}
	for i := 0; i < maxFailedTests+10; i++ {
		lines = append(lines, fmt.Sprintf("ExampleTest%03d > test FAILED", i))
	}
	for i := 0; i < maxBuildScanURLs+10; i++ {
		lines = append(lines, fmt.Sprintf("Build scan: https://develocity.example/s/%03d", i))
	}
	lines = append(lines, "BUILD SUCCESSFUL in 1s")

	summary, err := Reduce(gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"--console=plain", "-p", "smoke/projects/jvm-junit", ":tasks", "--all"},
		ProjectDir: projectDir,
		Source:     gradle.SourceSystem,
	}, runner.Result{
		ExitCode:   0,
		Duration:   time.Second,
		RawLogPath: writeTestLog(t, lines),
	})
	if err != nil {
		t.Fatalf("reduce bounded collections: %v", err)
	}

	if len(summary.ReportLines) > maxReportLines || len(summary.FailedTasks) > maxFailedTasks || len(summary.FailedTests) > maxFailedTests || len(summary.BuildScanURLs) > maxBuildScanURLs {
		t.Fatalf("summary collection count exceeded bounds: reports=%d tasks=%d tests=%d scans=%d", len(summary.ReportLines), len(summary.FailedTasks), len(summary.FailedTests), len(summary.BuildScanURLs))
	}
	if summary.Reducer == nil || len(summary.Reducer.Collections) < 4 {
		t.Fatalf("expected reducer collection completeness metadata, got %+v", summary.Reducer)
	}
	for name, collection := range summary.Reducer.Collections {
		if !collection.Truncated {
			t.Fatalf("expected %s collection to be marked truncated: %+v", name, collection)
		}
		if collection.RetainedBytes > int64(maxSummaryCollectionBytes) {
			t.Fatalf("%s retained bytes exceeded bound: %+v", name, collection)
		}
	}
}

func TestReduceBoundsSummaryCollectionBytes(t *testing.T) {
	long := strings.Repeat("x", maxSummaryCollectionBytes+1)
	summary, err := Reduce(gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"--console=plain", "-p", "smoke/projects/jvm-junit", ":tasks", "--all"},
		ProjectDir: t.TempDir(),
		Source:     gradle.SourceSystem,
	}, runner.Result{
		ExitCode: 0,
		Duration: time.Second,
		RawLogPath: writeTestLog(t, []string{
			long,
			"> Task :" + long + " FAILED",
			"ExampleTest > " + long + " FAILED",
			"Build scan: https://develocity.example/s/" + long,
			"BUILD SUCCESSFUL in 1s",
		}),
	})
	if err != nil {
		t.Fatalf("reduce byte-bounded collections: %v", err)
	}
	if summary.Reducer == nil {
		t.Fatal("expected reducer completeness metadata")
	}
	for _, name := range []string{"report_lines", "failed_tasks", "failed_tests", "build_scan_urls"} {
		collection, ok := summary.Reducer.Collections[name]
		if !ok || !collection.Truncated {
			t.Fatalf("expected byte truncation metadata for %s, got %+v", name, summary.Reducer.Collections)
		}
		if collection.RetainedBytes > int64(maxSummaryCollectionBytes) {
			t.Fatalf("%s retained bytes exceeded bound: %+v", name, collection)
		}
	}
}

func TestReduceRawInputLineLimitCountsOnlyDiscardedContent(t *testing.T) {
	cases := []struct {
		name          string
		contentBytes  int
		terminator    string
		wantPartial   bool
		wantDiscarded int64
	}{
		{name: "exact LF", contentBytes: maxReducerLineBytes, terminator: "\n"},
		{name: "exact CRLF", contentBytes: maxReducerLineBytes, terminator: "\r\n"},
		{name: "max plus one LF", contentBytes: maxReducerLineBytes + 1, terminator: "\n", wantPartial: true, wantDiscarded: 1},
		{name: "max plus one CRLF", contentBytes: maxReducerLineBytes + 1, terminator: "\r\n", wantPartial: true, wantDiscarded: 1},
		{name: "exact unterminated", contentBytes: maxReducerLineBytes},
		{name: "max plus one unterminated", contentBytes: maxReducerLineBytes + 1, wantPartial: true, wantDiscarded: 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "build-brief.log")
			if err := os.WriteFile(path, []byte(strings.Repeat("x", tc.contentBytes)+tc.terminator), 0o644); err != nil {
				t.Fatalf("write limit boundary log: %v", err)
			}
			summary, err := Reduce(gradle.Command{
				Executable: "/tmp/gradle",
				Args:       []string{"--console=plain", "build"},
				ProjectDir: t.TempDir(),
				Source:     gradle.SourceSystem,
			}, runner.Result{
				ExitCode:   0,
				Duration:   time.Second,
				RawLogPath: path,
			})
			if err != nil {
				t.Fatalf("reduce limit boundary: %v", err)
			}
			if tc.wantPartial {
				if summary.RawInput == nil || !summary.RawInput.Partial || summary.RawInput.TruncatedLines != 1 || summary.RawInput.TruncatedBytes != tc.wantDiscarded {
					t.Fatalf("expected discarded-content metadata, got %+v", summary.RawInput)
				}
				return
			}
			if summary.RawInput != nil {
				t.Fatalf("expected complete %d-byte line, got %+v", tc.contentBytes, summary.RawInput)
			}
		})
	}
}

func TestReduceLongFragmentedLineUsesRawInputCompleteness(t *testing.T) {
	line := strings.Repeat("x", maxReducerLineBytes+1) + " > Task :trailing FAILED"
	summary, err := Reduce(gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"--console=plain", "build"},
		ProjectDir: t.TempDir(),
		Source:     gradle.SourceSystem,
	}, runner.Result{
		ExitCode:   0,
		Duration:   time.Second,
		RawLogPath: writeTestLog(t, []string{line, "BUILD SUCCESSFUL in 1s"}),
	})
	if err != nil {
		t.Fatalf("reduce fragmented line: %v", err)
	}
	if summary.RawInput == nil || summary.RawInput.TruncatedLines != 1 || summary.RawInput.TruncatedBytes == 0 {
		t.Fatalf("expected raw input truncation metadata, got %+v", summary.RawInput)
	}
	if summary.ArtifactHintScan != nil {
		t.Fatalf("long non-artifact line must not report artifact hint truncation: %+v", summary.ArtifactHintScan)
	}
	if summary.Reducer == nil || !summary.Reducer.Partial || !contains(summary.Reducer.PartialFields, "failed_tasks") {
		t.Fatalf("expected failed task field to be partial, got %+v", summary.Reducer)
	}
	for _, field := range []string{"artifacts", "artifact_hint_scan", "diagnostics", "config_cache_status", "config_cache_report_url", "warning_count"} {
		if !contains(summary.Reducer.PartialFields, field) {
			t.Fatalf("expected raw truncation to mark %q partial, got %+v", field, summary.Reducer.PartialFields)
		}
	}
	encoded, err := json.Marshal(summary)
	if err != nil {
		t.Fatalf("marshal fragmented summary: %v", err)
	}
	text := string(encoded)
	if !strings.Contains(text, `"raw_input"`) || !strings.Contains(text, `"reducer"`) || !strings.Contains(text, `"partial":true`) {
		t.Fatalf("expected additive completeness metadata in JSON: %s", text)
	}
}

func TestReduceSkipsOversizedJUnitBeforeParsing(t *testing.T) {
	projectDir := t.TempDir()
	reportDir := filepath.Join(projectDir, "module", "build", "test-results", "test")
	if err := os.MkdirAll(reportDir, 0o755); err != nil {
		t.Fatalf("mkdir report dir: %v", err)
	}
	startTime := time.Now()
	content := []byte(`<testsuite><testcase name="before" classname="ExampleTest"></testcase>` + strings.Repeat("x", maxJUnitFileBytes) + `</testsuite>`)
	if err := os.WriteFile(filepath.Join(reportDir, "TEST-oversized.xml"), content, 0o644); err != nil {
		t.Fatalf("write oversized junit report: %v", err)
	}

	summary, err := Reduce(gradle.Command{
		Executable: "/tmp/gradle",
		Args:       []string{"--console=plain", "test"},
		ProjectDir: projectDir,
		Source:     gradle.SourceSystem,
	}, runner.Result{
		ExitCode:  1,
		Duration:  time.Second,
		StartTime: startTime,
		RawLogPath: writeTestLog(t, []string{
			"> Task :module:test FAILED",
			"Execution failed for task ':module:test'.",
			"BUILD FAILED in 1s",
		}),
	})
	if err != nil {
		t.Fatalf("reduce oversized junit report: %v", err)
	}
	if summary.JUnitScan == nil || !summary.JUnitScan.FileBytesTruncated || summary.JUnitScan.Parsed != 0 {
		t.Fatalf("expected oversized junit metadata without parsing, got %+v", summary.JUnitScan)
	}
	if len(summary.JUnitScan.Errors) != 0 {
		t.Fatalf("oversized junit should not be parsed as malformed XML: %+v", summary.JUnitScan)
	}
}

func TestReduceScopesReusedJUnitReports(t *testing.T) {
	for _, tc := range []struct {
		name       string
		args       []string
		wantPassed int
	}{
		{"qualified task", []string{":app:test"}, 1},
		{"multiple tasks", []string{":app:test", ":other:test"}, 2},
		{"unqualified task", []string{"test"}, 3},
		{"root task", []string{":test"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			projectDir := t.TempDir()
			start := time.Now()
			for _, relative := range []string{
				"build/test-results/test/TEST-root.xml",
				"app/build/test-results/test/TEST-app.xml",
				"app/build/test-results/integrationTest/TEST-integration.xml",
				"other/build/test-results/test/TEST-other.xml",
			} {
				path := filepath.Join(projectDir, relative)
				writeGeneratedFile(t, path, `<testsuite><testcase classname="Example" name="passes"/></testsuite>`)
				old := start.Add(-time.Hour)
				if err := os.Chtimes(path, old, old); err != nil {
					t.Fatal(err)
				}
			}
			unrelated := filepath.Join(projectDir, "unrelated/build/test-results/jvmTest/TEST-old.xml")
			writeGeneratedFile(t, unrelated, `<testsuite><testcase classname="Old" name="fails"><failure message="old failure"/></testcase></testsuite>`)
			old := start.Add(-time.Hour)
			if err := os.Chtimes(unrelated, old, old); err != nil {
				t.Fatal(err)
			}
			summary, err := Reduce(gradle.Command{Executable: "gradle", Args: tc.args, ProjectDir: projectDir}, runner.Result{
				ExitCode: 0, StartTime: start, RawLogPath: writeTestLog(t, []string{"BUILD SUCCESSFUL in 1s"}),
			})
			if err != nil {
				t.Fatal(err)
			}
			if summary.JUnitScan == nil || summary.JUnitScan.ResultsSource != "reused" {
				t.Fatalf("expected reused report provenance, got %+v", summary.JUnitScan)
			}
			if summary.PassedTestCount != tc.wantPassed || summary.FailedTestCount != 0 {
				t.Fatalf("expected %d passed, no failures; got %d passed, %d failed", tc.wantPassed, summary.PassedTestCount, summary.FailedTestCount)
			}
		})
	}
}

func TestReduceReusesOnlyObservedCachedTasks(t *testing.T) {
	for _, tc := range []struct {
		name         string
		args, events []string
		want         int
	}{
		{"check dependency", []string{":app:check"}, []string{"> Task :app:test UP-TO-DATE", "> Task :app:check UP-TO-DATE"}, 1},
		{"cache restored", []string{":app:check"}, []string{"> Task :app:test FROM-CACHE"}, 1},
		{"skipped", []string{":app:test"}, []string{"> Task :app:test SKIPPED"}, 0},
		{"no source", []string{":app:test"}, []string{"> Task :app:test NO-SOURCE"}, 0},
		{"excluded qualified", []string{":app:test", "-x", ":app:test"}, nil, 0},
		{"excluded unqualified", []string{":app:test", "-x", "test"}, nil, 0},
		{"check without events", []string{":app:check"}, nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := t.TempDir()
			start := time.Now()
			for _, task := range []string{"test", "integrationTest"} {
				path := filepath.Join(d, "app", "build", "test-results", task, "TEST-example.xml")
				writeGeneratedFile(t, path, `<testsuite><testcase name="passes"/></testsuite>`)
				old := start.Add(-time.Hour)
				if err := os.Chtimes(path, old, old); err != nil {
					t.Fatal(err)
				}
			}
			summary, err := Reduce(gradle.Command{Args: tc.args, ProjectDir: d}, runner.Result{StartTime: start, RawLogPath: writeTestLog(t, append(tc.events, "BUILD SUCCESSFUL"))})
			if err != nil {
				t.Fatal(err)
			}
			if summary.PassedTestCount != tc.want {
				t.Fatalf("passed=%d, want %d", summary.PassedTestCount, tc.want)
			}
		})
	}
}

func TestCachedJUnitTaskScopeIsBoundedAndReportsTruncation(t *testing.T) {
	invocation := analyzeSemanticInvocation([]string{"check"})
	for i := 0; i < maxCachedTaskEvents+1; i++ {
		invocation.observeTask(fmt.Sprintf("> Task :module%d:test UP-TO-DATE", i))
	}
	if len(invocation.cachedTasks.values) != maxCachedTaskEvents || !invocation.cachedTasks.truncated {
		t.Fatalf("unexpected cached scope: %+v", invocation.cachedTasks.metadata())
	}
	selection := findReusedJUnitReportFiles(t.TempDir(), time.Now(), invocation)
	if !selection.truncated {
		t.Fatal("truncated task scope must mark report selection partial")
	}
}

func TestReduceClassifiesFreshCachedJUnitReports(t *testing.T) {
	for _, mixed := range []bool{false, true} {
		t.Run(fmt.Sprintf("mixed=%v", mixed), func(t *testing.T) {
			d := t.TempDir()
			start := time.Now()
			writeGeneratedFile(t, filepath.Join(d, "app/build/test-results/test/TEST-cache.xml"), `<testsuite><testcase name="cached"/></testsuite>`)
			events := []string{"> Task :app:test FROM-CACHE"}
			want := "reused"
			if mixed {
				writeGeneratedFile(t, filepath.Join(d, "other/build/test-results/test/TEST-current.xml"), `<testsuite><testcase name="executed"/></testsuite>`)
				events = append(events, "> Task :other:test")
				want = "mixed"
			}
			summary, err := Reduce(gradle.Command{Args: []string{"test"}, ProjectDir: d}, runner.Result{StartTime: start, RawLogPath: writeTestLog(t, append(events, "BUILD SUCCESSFUL"))})
			if err != nil {
				t.Fatal(err)
			}
			if summary.JUnitScan == nil || summary.JUnitScan.ResultsSource != want {
				t.Fatalf("want %s, got %+v", want, summary.JUnitScan)
			}
		})
	}
}

func TestReduceScopesFreshJUnitReportsWithinTimeSkew(t *testing.T) {
	d := t.TempDir()
	start := time.Now()
	for _, module := range []string{"app", "other"} {
		path := filepath.Join(d, module, "build/test-results/test/TEST-example.xml")
		report := `<testsuite><testcase name="passes"/></testsuite>`
		if module == "other" {
			report = `<testsuite><testcase name="old"><failure message="old failure"/></testcase></testsuite>`
		}
		writeGeneratedFile(t, path, report)
		recent := start.Add(-500 * time.Millisecond)
		if err := os.Chtimes(path, recent, recent); err != nil {
			t.Fatal(err)
		}
	}
	summary, err := Reduce(gradle.Command{Args: []string{":app:test"}, ProjectDir: d}, runner.Result{StartTime: start, RawLogPath: writeTestLog(t, []string{"> Task :app:test UP-TO-DATE", "BUILD SUCCESSFUL"})})
	if err != nil {
		t.Fatal(err)
	}
	if summary.PassedTestCount != 1 || summary.FailedTestCount != 0 || len(summary.FailedTests) != 0 {
		t.Fatalf("unrelated recent results included: passed=%d failed=%d failures=%v", summary.PassedTestCount, summary.FailedTestCount, summary.FailedTests)
	}
	if summary.JUnitScan == nil || summary.JUnitScan.ResultsSource != "reused" {
		t.Fatalf("expected reused provenance, got %+v", summary.JUnitScan)
	}
}
