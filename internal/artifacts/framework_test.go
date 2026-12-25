package artifacts

import (
	"path/filepath"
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
