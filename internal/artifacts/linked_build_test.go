package artifacts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStandardOutputUnderLinkedBuild(t *testing.T) {
	for _, relative := range []bool{false, true} {
		project := t.TempDir()
		module := filepath.Join(project, "app")
		target := t.TempDir()
		if err := os.Mkdir(module, 0700); err != nil {
			t.Fatal(err)
		}
		archive := filepath.Join(target, "libs", "app.jar")
		writeFile(t, archive, "jar")
		writeFile(t, filepath.Join(target, "extra", "not-an-output.jar"), "not for hints")
		link := target
		if relative {
			var err error
			link, err = filepath.Rel(module, target)
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink(link, filepath.Join(module, "build")); err != nil {
			t.Skip(err)
		}
		hints := []string{"app/build/libs/app.jar", "app/build/extra/not-an-output.jar"}
		before := Capture(project)
		if len(before.ArtifactEntries) != 1 {
			t.Fatalf("missing linked snapshot: %+v", before.ArtifactEntries)
		}
		available := FindAvailableWithMetadata(project, hints)
		writeFile(t, archive, "new archive")
		changed := FindGeneratedWithMetadata(project, time.Now(), before, hints)
		for _, result := range []AvailableResult{available, {Artifacts: changed.Artifacts, Metadata: changed.Metadata}} {
			if result.Metadata.ErrorCount != 0 || len(result.Artifacts) != 1 || result.Artifacts[0].Path != "app/build/libs/app.jar" {
				t.Errorf("linked build, relative=%v: %+v", relative, result)
			}
		}
	}
}

func TestRejectedStandardRootDoesNotExposeCandidate(t *testing.T) {
	project := t.TempDir()
	build := filepath.Join(project, "app", "build")
	if err := os.MkdirAll(build, 0700); err != nil {
		t.Fatal(err)
	}
	external := t.TempDir()
	writeFile(t, filepath.Join(external, "apk", "hidden-name.apk"), "rejected")
	if err := os.Symlink(external, filepath.Join(build, "outputs")); err != nil {
		t.Skip(err)
	}
	got := FindAvailableWithMetadata(project, []string{"app/build/outputs/apk/absent.apk"})
	if len(got.Artifacts) != 0 || strings.Contains(strings.Join(got.Metadata.Errors, " "), "hidden-name") {
		t.Fatalf("external output disclosed: %+v", got)
	}
}

func TestAbsoluteBuildLinkThroughProjectAliasWithUnrelatedHint(t *testing.T) {
	base := t.TempDir()
	parent := filepath.Join(base, "real")
	project := filepath.Join(parent, "project")
	alias := filepath.Join(base, "alias")
	target := filepath.Join(project, "real-build")
	writeFile(t, filepath.Join(target, "libs", "app.jar"), "jar")
	if err := os.Symlink(parent, alias); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink(target, filepath.Join(project, "build")); err != nil {
		t.Skip(err)
	}
	got := FindAvailableWithMetadata(filepath.Join(alias, "project"), []string{"unrelated.jar"})
	if got.Metadata.ErrorCount != 0 || len(got.Artifacts) != 1 || got.Artifacts[0].Path != "build/libs/app.jar" {
		t.Fatalf("lost linked output under checkout alias: %+v", got)
	}
}
