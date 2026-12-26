package artifacts

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"
)

func TestDiscoverBuildRoots(t *testing.T) {
	project := t.TempDir()
	for _, name := range []string{
		"app/build/libs/current.jar",
		"app/build/subproject/build/libs/nested.jar",
		"lib/src/feature/build/libs/other.jar",
		".gradle/build/libs/cache.jar",
		"buildSrc/build/libs/logic.jar",
		"file/build",
	} {
		writeFile(t, filepath.Join(project, name), "data")
	}
	got := FindAvailableWithMetadata(project, nil)
	if got.Metadata.ErrorCount != 0 || got.Metadata.Discovered != 2 ||
		!containsArtifact(got.Artifacts, "JAR", "app/build/libs/current.jar") ||
		!containsArtifact(got.Artifacts, "JAR", "lib/src/feature/build/libs/other.jar") {
		t.Fatalf("unexpected artifact roots: %+v", got)
	}
	root := filepath.Join(project, "app", "build")
	if s := Capture(root); len(s.ArtifactEntries) != 1 {
		t.Fatalf("expected a project rooted at build to be captured once, got %+v", s)
	}
	if got := FindAvailableWithMetadata(filepath.Join(project, "missing"), nil); got.Metadata.ErrorCount != 1 {
		t.Fatalf("missing project error was lost: %+v", got)
	}
}

func TestWalkBuildDirsParallelPreservesLexicalOrder(t *testing.T) {
	project := t.TempDir()
	for _, mod := range []string{"m05", "m01", "m04", "m02", "m03", "m06", "m00"} {
		writeFile(t, filepath.Join(project, mod, "build", "libs", "a.jar"), "jar")
		writeFile(t, filepath.Join(project, mod, "src", "main", "A.java"), "class A{}")
	}
	var got []string
	walkBuildDirs(project, func(p string, err error) {
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		rel, err := filepath.Rel(project, p)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, filepath.ToSlash(rel))
	})
	want := []string{"m00/build", "m01/build", "m02/build", "m03/build", "m04/build", "m05/build", "m06/build"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestWalkBuildDirsParallelPreservesErrorOrder(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("chmod permission test requires non-root Unix")
	}
	project := t.TempDir()
	for _, mod := range []string{"m00", "m01", "m02", "m03", "m04", "m05"} {
		writeFile(t, filepath.Join(project, mod, "build", "libs", "a.jar"), "jar")
	}
	blocked := filepath.Join(project, "m02", "sub")
	if err := os.MkdirAll(blocked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(blocked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(blocked, 0o755) })

	var events []string
	walkBuildDirs(project, func(p string, err error) {
		rel, rerr := filepath.Rel(project, p)
		if rerr != nil {
			t.Fatal(rerr)
		}
		tag := "ok:" + filepath.ToSlash(rel)
		if err != nil {
			tag = "err:" + filepath.ToSlash(rel)
		}
		events = append(events, tag)
	})
	want := []string{
		"ok:m00/build",
		"ok:m01/build",
		"ok:m02/build",
		"err:m02/sub",
		"ok:m03/build",
		"ok:m04/build",
		"ok:m05/build",
	}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("got %v, want %v", events, want)
	}
}

func BenchmarkDiscoverBuildRoots(b *testing.B) {
	project := b.TempDir()
	const modules = 8
	for i := range modules {
		module := filepath.Join(project, fmt.Sprintf("feature%02d", i))
		for _, dir := range []string{"src/main/java", "build/libs"} {
			if err := os.MkdirAll(filepath.Join(module, dir), 0755); err != nil {
				b.Fatal(err)
			}
		}
		for n := range 256 {
			if err := os.WriteFile(filepath.Join(module, "src/main/java", fmt.Sprintf("Source%d.java", n)), nil, 0600); err != nil {
				b.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(module, "build/libs/library.jar"), []byte("jar"), 0600); err != nil {
			b.Fatal(err)
		}
	}
	start := time.Now()
	b.ReportAllocs()
	for b.Loop() {
		before := Capture(project)
		generated := FindGeneratedWithMetadata(project, start, before, nil)
		available := FindAvailableWithMetadata(project, nil)
		if len(before.ArtifactEntries) != modules || generated.Metadata.Discovered != 0 || available.Metadata.Discovered != modules || available.Metadata.ErrorCount+generated.Metadata.ErrorCount != 0 {
			b.Fatal("unexpected artifact scan results")
		}
	}
}
