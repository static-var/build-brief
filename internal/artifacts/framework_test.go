package artifacts

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStandardRootTreatsFrameworkAsOneArtifact(t *testing.T) {
	project := t.TempDir()
	before := Capture(project)
	const wrapper = "app/build/XCFrameworks/Wrapper.framework"
	const kit = wrapper + "/Kit.xcframework"
	writeFile(t, filepath.Join(project, wrapper, "Info.plist"), "outer")
	writeFile(t, filepath.Join(project, kit, "Info.plist"), "kit")
	hints := []string{kit}
	generated := FindGeneratedWithMetadata(project, time.Time{}, before, hints)
	available := FindAvailableWithMetadata(project, hints)
	for _, result := range [][]Artifact{generated.Artifacts, available.Artifacts} {
		if len(result) != 1 || result[0] != (Artifact{Kind: "FRAMEWORK", Path: wrapper, SizeBytes: 8}) {
			t.Fatalf("expected a single bundle, got %+v", result)
		}
	}
	unchanged := FindGeneratedWithMetadata(project, time.Time{}, Capture(project), hints)
	if unchanged.Metadata.Discovered != 0 || len(unchanged.Artifacts) != 0 {
		t.Fatalf("unchanged bundle contents appear as new artifacts: %+v", unchanged)
	}
}

func TestFrameworkHintParentSteps(t *testing.T) {
	const wrapper = "custom-output/Wrapper.framework"
	const kit = wrapper + "/Kit.xcframework"
	for _, bundle := range []string{wrapper, kit} {
		if got := NormalizeHint(bundle + ".."); got != bundle {
			t.Errorf("expected trailing punctuation to be removed, got %q", got)
		}
	}
	for _, suffix := range []string{"/..", "/..;", `\..`} {
		if got := NormalizeHint(wrapper + suffix); got != "" {
			t.Errorf("expected no bundle for %q, got %q", wrapper+suffix, got)
		}
	}
	for _, tc := range []struct{ suffix, want string }{
		{"/../Info.plist", wrapper},
		{`\..\Info.plist`, wrapper},
		{"/..", wrapper},
		{"/ios/./../Info.plist", kit},
		{"/ios//../../Info.plist", wrapper},
		{"/../../sibling.jar", ""},
		{"/../../../../outside.jar", ""},
	} {
		if got := NormalizeHint(kit + tc.suffix); got != tc.want {
			t.Errorf("NormalizeHint(%q) = %q, want %q", kit+tc.suffix, got, tc.want)
		}
	}
	project := t.TempDir()
	writeFile(t, filepath.Join(project, kit, "Info.plist"), "kit")
	writeFile(t, filepath.Join(project, wrapper, "Info.plist"), "outer")
	writeFile(t, filepath.Join(project, "custom-output/sibling.jar"), "sibling")
	hints := []string{kit + "/../Info.plist", kit + "/../../sibling.jar"}
	got := FindAvailableWithMetadata(project, hints)
	if len(got.Artifacts) != 1 || !containsArtifact(got.Artifacts, "FRAMEWORK", wrapper) {
		t.Fatalf("unexpected navigated hints: %+v", got)
	}
}

func TestFrameworkReportsUnreadableContents(t *testing.T) {
	project := t.TempDir()
	hidden := filepath.Join(project, "app/build/XCFrameworks/Kit.xcframework/hidden")
	writeFile(t, filepath.Join(hidden, "Info.plist"), "contents")
	readable := Capture(project)
	if err := os.Chmod(hidden, 0); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = os.Chmod(hidden, 0755) })
	if _, err := os.ReadDir(hidden); err == nil {
		t.Skip("process can still read the directory")
	}
	started := time.Now().Add(time.Hour)
	lost := FindGeneratedWithMetadata(project, started, readable, nil)
	if lost.Metadata.ErrorCount != 1 || len(lost.Artifacts) != 0 {
		t.Errorf("a partial read must not turn the bundle into a new artifact: %+v", lost)
	}
	const kit = "app/build/XCFrameworks/Kit.xcframework"
	visible := filepath.Join(project, kit, "output")
	writeFile(t, visible, "rebuilt")
	changed := time.Now().Add(time.Minute)
	if err := os.Chtimes(visible, changed, changed); err != nil {
		t.Fatal(err)
	}
	rebuilt := FindGeneratedWithMetadata(project, changed, readable, nil)
	if rebuilt.Metadata.ErrorCount != 1 || len(rebuilt.Artifacts) != 1 || rebuilt.Artifacts[0].Path != kit {
		t.Errorf("expected rebuilt framework and read error, got %+v", rebuilt)
	}
	for i := range maxArtifactsReported + 1 {
		writeFile(t, filepath.Join(project, "app/build/XCFrameworks", fmt.Sprintf("lib-%02d.jar", i)), "jar")
	}
	hints := []string{kit, "app/build/XCFrameworks/lib-20.jar"}
	before := Capture(project)
	generated := FindGeneratedWithMetadata(project, started, before, hints)
	available := FindAvailableWithMetadata(project, hints)
	if got := available.Metadata.Discovered; got != maxArtifactsReported+2 {
		t.Errorf("expected each file to be counted once, got %d", got)
	}
	for _, scan := range []ScanMetadata{generated.Metadata, available.Metadata} {
		if scan.ErrorCount != 1 || len(scan.Errors) != 1 || !strings.Contains(scan.Errors[0], "hidden") || strings.Contains(scan.Errors[0], project) {
			t.Errorf("expected an error relative to the project, got %+v", scan)
		}
	}
	if err := os.Chmod(hidden, 0755); err != nil {
		t.Fatal(err)
	}
	after := FindGeneratedWithMetadata(project, started, before, hints)
	if !after.Metadata.SnapshotTruncated || len(after.Artifacts) != 0 {
		t.Errorf("a partial snapshot must not report an unchanged framework as new: %+v", after)
	}
	const jar = "app/build/libs/copied.jar"
	writeFile(t, filepath.Join(project, jar), "jar")
	copied := FindGeneratedWithMetadata(project, started, before, hints)
	if len(copied.Artifacts) != 1 || copied.Artifacts[0].Path != jar {
		t.Errorf("a partial bundle must not hide a new JAR with an old timestamp: %+v", copied)
	}
}

func TestEscapedArtifactScanErrors(t *testing.T) {
	collector := newArtifactCollector("project")
	collector.addError(filepath.Join("project", "hidden\nentry"), errors.New("no access\x1b[0m"))
	msg := collector.metadata.Errors[0]
	if strings.ContainsAny(msg, "\n\x1b") || int64(len(msg)) != collector.metadata.ErrorBytes {
		t.Fatalf("unexpected scan error: %q", msg)
	}
}

func TestUnreadableSiblingDoesNotInvalidateScannedOutputs(t *testing.T) {
	project := t.TempDir()
	const root = "app/build/XCFrameworks/"
	const nested = root + "Wrapper.framework/Kit.xcframework"
	writeFile(t, filepath.Join(project, nested, "Info.plist"), "kit")
	for i := range maxArtifactsReported + 1 {
		writeFile(t, filepath.Join(project, root, fmt.Sprintf("lib-%02d.jar", i)), "jar")
	}
	blocked := filepath.Join(project, root, "unreadable")
	writeFile(t, filepath.Join(blocked, "ignored"), "contents")
	const hiddenWrapper = root + "unreadable/Hidden.framework"
	const hiddenKit = hiddenWrapper + "/Kit.xcframework"
	writeFile(t, filepath.Join(project, hiddenKit, "Info.plist"), "hidden kit")
	before := Capture(project)
	const recovered = root + "unreadable/recovered.jar"
	writeFile(t, filepath.Join(project, recovered), "recovered")
	if err := os.Chmod(blocked, 0100); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = os.Chmod(blocked, 0755) })
	if _, err := os.ReadDir(blocked); err == nil {
		t.Skip("process can still read the directory")
	}
	hints := []string{nested, root + "lib-20.jar", recovered, hiddenKit, hiddenWrapper}
	available := FindAvailableWithMetadata(project, hints)
	if available.Metadata.ErrorCount != 1 || available.Metadata.Discovered != maxArtifactsReported+4 || !containsArtifact(available.Artifacts, "FRAMEWORK", hiddenWrapper) {
		t.Errorf("expected a single discovery per output and one read error: %+v", available.Metadata)
	}
	generated := FindGeneratedWithMetadata(project, time.Time{}, before, hints)
	if generated.Metadata.ErrorCount != 1 || generated.Metadata.Discovered != 1 || !containsArtifact(generated.Artifacts, "JAR", recovered) {
		t.Errorf("expected only the hinted JAR and one read error: %+v", generated)
	}
}

func TestPartialFrameworkDoesNotProveRebuild(t *testing.T) {
	start := time.Now()
	before := SnapshotEntry{partial: true, ModTimeUnixNano: start.Add(-time.Hour).UnixNano()}
	for _, partial := range []bool{true, false} {
		visible := SnapshotEntry{partial: partial, ModTimeUnixNano: start.UnixNano()}
		if snapshotChanged(before, visible, start) {
			t.Errorf("a newly readable file was mistaken for a rebuild (partial=%v)", partial)
		}
	}
}

func TestRecoveredBundleHintUsesPlatformCaseRules(t *testing.T) {
	root := t.TempDir()
	hints := []string{filepath.Join(root, "Hidden.framework", "Kit.xcframework"), filepath.Join(root, "hidden.framework")}
	c := newArtifactCollector(root)
	c.setCoverage(root, hints, false)
	if !c.claimHint(hints[0]) || c.claimHint(hints[1]) != (filepath.Separator == '/') {
		t.Fatalf("incorrect bundle identity for %v", hints)
	}
}
