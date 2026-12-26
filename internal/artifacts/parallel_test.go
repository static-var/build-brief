package artifacts

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestParallelArtifactScanMatchesSequentialDeterministically(t *testing.T) {
	project := t.TempDir()
	baseTime := time.Now().Add(-time.Hour).Truncate(time.Second)

	for m := 0; m < 28; m++ {
		mod := filepath.Join(project, fmt.Sprintf("module%02d", m))
		jar := filepath.Join(mod, "build", "libs", fmt.Sprintf("mod%02d.jar", m))
		cls := filepath.Join(mod, "build", "classes", "java", "main", "A.class")
		gen := filepath.Join(mod, "build", "generated", "source", "G.java")
		for _, p := range []string{jar, cls, gen} {
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("payload"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(p, baseTime, baseTime); err != nil {
				t.Fatal(err)
			}
		}
	}

	snap := Capture(project)
	if snap.Metadata.ArtifactEntries.Discovered != 28 || snap.Metadata.ClassEntries.Discovered != 28 || snap.Metadata.CodegenEntries.Discovered != 28 {
		t.Fatalf("unexpected snapshot counts: %+v", snap.Metadata)
	}

	// Update every module so discovered > maxArtifactsReported (20) triggers truncation merge.
	start := time.Now().Add(time.Second)
	for m := 0; m < 28; m++ {
		mod := filepath.Join(project, fmt.Sprintf("module%02d", m))
		for _, rel := range []string{
			filepath.Join("build", "libs", fmt.Sprintf("mod%02d.jar", m)),
			filepath.Join("build", "classes", "java", "main", "A.class"),
			filepath.Join("build", "generated", "source", "G.java"),
		} {
			p := filepath.Join(mod, rel)
			if err := os.WriteFile(p, []byte("updated-payload"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(p, start, start); err != nil {
				t.Fatal(err)
			}
		}
	}

	first := FindGeneratedWithMetadata(project, start, snap, nil)
	if first.Metadata.Discovered != 28 || len(first.Artifacts) != maxArtifactsReported || !first.Metadata.Truncated {
		t.Fatalf("unexpected generated result: discovered=%d len=%d truncated=%v", first.Metadata.Discovered, len(first.Artifacts), first.Metadata.Truncated)
	}
	if first.ClassCount != 28 || first.CodegenCount != 28 {
		t.Fatalf("expected 28 changed classes and codegen, got class=%d codegen=%d", first.ClassCount, first.CodegenCount)
	}

	for i := 0; i < 5; i++ {
		next := FindGeneratedWithMetadata(project, start, snap, nil)
		if !reflect.DeepEqual(first, next) {
			t.Fatalf("non-deterministic FindGeneratedWithMetadata on iteration %d", i)
		}
	}

	availFirst := FindAvailableWithMetadata(project, nil)
	if availFirst.Metadata.Discovered != 28 || len(availFirst.Artifacts) != maxArtifactsReported || !availFirst.Metadata.Truncated {
		t.Fatalf("unexpected available result: %+v", availFirst.Metadata)
	}
	for i := 0; i < 5; i++ {
		availNext := FindAvailableWithMetadata(project, nil)
		if !reflect.DeepEqual(availFirst, availNext) {
			t.Fatalf("non-deterministic FindAvailableWithMetadata on iteration %d", i)
		}
	}
}

func TestParallelScanIsolatesHintRewritesAndPreservesPartialSnapshot(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("chmod permission test requires non-root Unix")
	}
	project := t.TempDir()
	// Module A has a partly unreadable XCFramework bundle; Module B..E are normal.
	bundle := filepath.Join(project, "modA", "build", "XCFrameworks", "release", "Core.xcframework")
	blocked := filepath.Join(bundle, "ios-arm64", "Core.framework")
	innerHint := filepath.Join(blocked, "Core.framework")
	if err := os.MkdirAll(blocked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "Info.plist"), []byte("plist"), 0o600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		jar := filepath.Join(project, fmt.Sprintf("mod%d", i), "build", "libs", "lib.jar")
		if err := os.MkdirAll(filepath.Dir(jar), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(jar, []byte("jar"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.Chmod(blocked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(blocked, 0o755) })

	snap := Capture(project)
	if !snap.Metadata.ArtifactEntries.partial || !snap.Metadata.Truncated() {
		t.Fatalf("expected partial snapshot metadata to survive parallel merge, got %+v", snap.Metadata)
	}

	hints := []string{innerHint, filepath.Join(project, "mod0", "build", "libs", "lib.jar")}
	gen := FindGeneratedWithMetadata(project, time.Now().Add(-time.Minute), snap, hints)
	if !gen.Metadata.SnapshotTruncated {
		t.Fatalf("expected SnapshotTruncated=true from partial snapshot")
	}
	avail := FindAvailableWithMetadata(project, hints)
	if avail.Metadata.ErrorCount == 0 {
		t.Fatalf("expected unreadable bundle error to be recorded")
	}
}

func TestParallelScanSkipsSymlinkedClassAndCodegenRoots(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires elevated privileges on Windows")
	}
	project := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "A.class"), []byte("CAFE"), 0o600); err != nil {
		t.Fatal(err)
	}
	buildDir := filepath.Join(project, "app", "build")
	if err := os.MkdirAll(buildDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(buildDir, "classes")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(buildDir, "generated")); err != nil {
		t.Fatal(err)
	}

	snap := Capture(project)
	if len(snap.ClassEntries) != 0 || len(snap.CodegenEntries) != 0 {
		t.Fatalf("expected symlinked classes/generated roots to be skipped, got classes=%d codegen=%d", len(snap.ClassEntries), len(snap.CodegenEntries))
	}
	gen := FindGeneratedWithMetadata(project, time.Now().Add(-time.Minute), snap, nil)
	if gen.ClassCount != 0 || gen.CodegenCount != 0 {
		t.Fatalf("expected 0 changed counts for symlinked roots, got class=%d codegen=%d", gen.ClassCount, gen.CodegenCount)
	}
}

func TestInspectBuildDirHandlesNonSearchableAndCaseInsensitiveAndFIFO(t *testing.T) {
	// Case-insensitive presence detection
	dir := t.TempDir()
	for _, name := range []string{"LIBS", "Generated", "xcframeworks"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	p := inspectOutputs(nil, dir)
	if p == nil || !p.has("libs") || !p.has("generated") || !p.has("XCFrameworks") || p.has("bin") {
		t.Fatalf("expected case-insensitive root presence, got %+v", p)
	}

	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		return
	}

	// Non-searchable (0400) empty build directory must NOT skip probes (must report EACCES).
	proj := t.TempDir()
	buildDir := filepath.Join(proj, "mod", "build")
	if err := os.MkdirAll(buildDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(buildDir, 0o400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(buildDir, 0o755) })
	if p2 := inspectOutputs(nil, buildDir); p2 != nil {
		t.Fatalf("expected non-searchable build dir to fall back to direct probes")
	}
	avail := FindAvailableWithMetadata(proj, nil)
	if avail.Metadata.ErrorCount == 0 {
		t.Fatalf("expected EACCES errors from non-searchable build dir")
	}
}

func TestParallelScanPreservesInterleavedWalkErrorOrder(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("chmod permission test requires non-root Unix")
	}
	previous := runtime.GOMAXPROCS(3)
	t.Cleanup(func() { runtime.GOMAXPROCS(previous) })

	project := t.TempDir()
	aLibs := filepath.Join(project, "a", "build", "libs")
	cLibs := filepath.Join(project, "c", "build", "libs")
	zDir := filepath.Join(project, "z")
	// The three scans fill the queue. Reporting z drains a but leaves c queued.
	for _, path := range []string{aLibs, filepath.Join(project, "b", "build"), cLibs, zDir} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{aLibs, cLibs, zDir} {
		if err := os.Chmod(path, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, 0o755) })
	}

	errs := FindAvailableWithMetadata(project, nil).Metadata.Errors
	want := []string{"a/build/libs", "c/build/libs", "z"}
	if len(errs) != len(want) {
		t.Fatalf("expected errors for %v, got %v", want, errs)
	}
	for i, path := range want {
		if !strings.HasPrefix(errs[i], path+": ") {
			t.Fatalf("expected error order %v, got %v", want, errs)
		}
	}
}
