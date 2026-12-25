package artifacts

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDirectHintsStayInsideProject(t *testing.T) {
	project := t.TempDir()
	const wrapper = "buildSrc/build/XCFrameworks/Wrapper.framework"
	target := filepath.Join(project, "module")
	outside := t.TempDir()
	for _, dir := range []string{target, outside} {
		writeFile(t, filepath.Join(dir, "Kit.xcframework", "ios", "Kit"), "binary")
		writeFile(t, filepath.Join(dir, "app.jar"), "jar")
	}
	parent := filepath.Join(project, wrapper)
	if err := os.MkdirAll(parent, 0755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, to string
		accepted bool
	}{
		{"outside", outside, false},
		{"relative", filepath.Join("..", "..", "..", "..", "module"), true},
		{"absolute", target, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.Symlink(tc.to, filepath.Join(parent, tc.name)); err != nil {
				t.Skip(err)
			}
			files := filepath.Join(project, "buildSrc/build/XCFrameworks/files")
			if err := os.MkdirAll(files, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(tc.to, filepath.Join(files, tc.name)); err != nil {
				t.Fatal(err)
			}
			prefix := wrapper + "/" + tc.name + "/"
			hints := []string{prefix + "Kit.xcframework", "buildSrc/build/XCFrameworks/files/" + tc.name + "/app.jar"}
			generated := FindGeneratedWithMetadata(project, time.Time{}, Snapshot{}, hints)
			available := FindAvailableWithMetadata(project, hints)
			for _, got := range []AvailableResult{{Artifacts: generated.Artifacts, Metadata: generated.Metadata}, available} {
				if !tc.accepted {
					if got.Metadata.Discovered != 0 || got.Metadata.ErrorCount != 0 {
						t.Fatalf("escaped the project: %+v", got)
					}
				} else if len(got.Artifacts) != 2 || !containsArtifact(got.Artifacts, "XCFRAMEWORK", hints[0]) || !containsArtifact(got.Artifacts, "JAR", hints[1]) || got.Artifacts[0].SizeBytes+got.Artifacts[1].SizeBytes != 9 {
					t.Fatalf("missing local outputs: %+v", got)
				}
			}
		})
	}
}
