package artifacts

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestFallbackKeepsOriginalCheckout(t *testing.T) {
	for _, mode := range []string{"cached", "scoped retry"} {
		t.Run(mode, func(t *testing.T) {
			project := filepath.Join(t.TempDir(), "project")
			writeFile(t, filepath.Join(project, "build", "libs", "original.jar"), "original")
			c := newArtifactCollector(project)
			c.pinHints()
			defer c.closeHints()
			if c.hintRoot == nil {
				t.Fatal("could not pin project")
			}
			scope := []string{"app"}
			c.available = c.fallbackCollector(scope)
			result := GeneratedResult{ClassCount: 3, CodegenCount: 1, Metadata: ScanMetadata{
				SnapshotTruncated: true, HintsTruncated: true, Truncated: true,
			}}
			if mode == "scoped retry" {
				result.Metadata.ErrorCount = 1
				result.Metadata.Errors = []string{"earlier build error"}
				result.Metadata.ErrorBytes = int64(len(result.Metadata.Errors[0]))
			}
			if err := os.Rename(project, project+"-old"); err != nil {
				t.Skip(err)
			}
			writeFile(t, filepath.Join(project, "other", "build", "libs", "only.jar"), "replacement")
			got := c.withAvailable(result, nil, scope)
			if len(got.Artifacts) != 0 || got.Metadata.ErrorCount == 0 || !got.Metadata.Truncated || got.ClassCount != 0 || got.CodegenCount != 0 {
				t.Fatalf("returned results after a checkout change: %+v", got)
			}
			meta := got.Metadata
			if !meta.SnapshotTruncated || !meta.HintsTruncated || meta.Discovered != 0 || meta.Reported != 0 || meta.Skipped != 0 {
				t.Errorf("lost diagnostics or retained artifact totals: %+v", meta)
			}
			if mode == "scoped retry" && (meta.ErrorCount < 2 || len(meta.Errors) < 2 || meta.Errors[0] != "earlier build error" || !strings.Contains(meta.Errors[len(meta.Errors)-1], "project directory changed")) {
				t.Errorf("lost or reordered scan errors: %+v", meta)
			}
		})
	}
}

func TestRejectedUnscopedRetryKeepsEveryDiagnostic(t *testing.T) {
	generated := ScanMetadata{HintsTruncated: true, ErrorCount: 1, Errors: []string{"first"}}
	scoped := ScanMetadata{SnapshotTruncated: true, Discovered: 3, Reported: 2, Skipped: 1, ErrorCount: 1, Errors: []string{"second"}}
	retry := ScanMetadata{Truncated: true, ErrorCount: 1, Errors: []string{"changed"}}
	got := rejectedFallback(generated, scoped, retry).Metadata
	if strings.Join(got.Errors, ",") != "first,second,changed" || got.ErrorCount != 3 || got.ErrorBytes != 18 || !got.HintsTruncated || !got.SnapshotTruncated || !got.Truncated || got.Discovered != 0 || got.Reported != 0 || got.Skipped != 0 {
		t.Fatalf("unexpected retry metadata: %+v", got)
	}
}

func TestRejectedFallbackReservesRoomForCheckoutChange(t *testing.T) {
	const reason = ".: project directory changed during artifact discovery"
	rejected := ScanMetadata{Truncated: true, ErrorCount: 1, Errors: []string{reason}}
	for _, limit := range []string{"count", "bytes"} {
		t.Run(limit, func(t *testing.T) {
			details := []string{"first"}
			if limit == "count" {
				for len(details) < maxScanErrors {
					details = append(details, strings.Repeat("x", len(details)))
				}
			} else {
				details = append(details, strings.Repeat("x", maxScanErrorBytes-len(details[0])))
			}
			earlier := ScanMetadata{ErrorCount: len(details), Errors: details, HintsTruncated: true}
			got := rejectedFallback(earlier, rejected).Metadata
			want := strings.Join(details[:len(details)-1], "\n") + "\n" + reason
			wantBytes := int64(len(want) - (len(details) - 1))
			if strings.Join(got.Errors, "\n") != want || got.ErrorBytes != wantBytes || got.ErrorCount != len(details)+1 ||
				!got.ErrorsTruncated || !got.Truncated || !got.HintsTruncated {
				t.Fatalf("unexpected retained errors: details=%d, total=%d, bytes=%d, truncated=%v", len(got.Errors), got.ErrorCount, got.ErrorBytes, got.ErrorsTruncated)
			}
		})
	}
}

func TestAssemblyFallbackUsesLinkedBuildWithoutTrustingOtherHints(t *testing.T) {
	project := t.TempDir()
	module := filepath.Join(project, "app")
	if err := os.Mkdir(module, 0700); err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	writeFile(t, filepath.Join(target, "libs", "release.jar"), "output")
	writeFile(t, filepath.Join(target, "custom", "extra.jar"), "ignored")
	if err := os.Symlink(target, filepath.Join(module, "build")); err != nil {
		t.Skip(err)
	}
	snapshot := Capture(project)
	for _, hints := range [][]string{nil, {"app/build/custom/extra.jar"}} {
		got := FindGeneratedOrAvailable(project, time.Now(), snapshot, hints, []string{"app"})
		if got.Metadata.ErrorCount != 0 || len(got.Artifacts) != 1 || got.Artifacts[0].Path != "app/build/libs/release.jar" || got.Artifacts[0].SizeBytes != 6 {
			t.Fatalf("unexpected linked fallback: %+v", got)
		}
	}
}

func TestAssemblyScanUsesOriginalCheckoutDuringReplacement(t *testing.T) {
	project := filepath.Join(t.TempDir(), "project")
	build := filepath.Join(project, "app", "build")
	writeFile(t, filepath.Join(build, "libs", "app.jar"), "original")
	writeFile(t, filepath.Join(build, "libs", "extra.jar"), "extra")
	writeFile(t, filepath.Join(project, "other", "build", "libs", "other.jar"), "other")
	writeFile(t, filepath.Join(build, "classes", "Main.class"), "java")
	writeFile(t, filepath.Join(build, "tmp", "kotlin-classes", "MainKt.class"), "kotlin")
	writeFile(t, filepath.Join(build, "generated", "Source.kt"), "generated")

	c := newArtifactCollector(project)
	c.pinHints()
	defer c.closeHints()
	if c.hintRoot == nil {
		t.Fatal("could not pin checkout")
	}
	if err := os.Rename(project, project+"-old"); err != nil {
		t.Skip(err)
	}
	writeFile(t, filepath.Join(build, "libs", "app.jar"), "replacement")
	writeFile(t, filepath.Join(build, "classes", "New.class"), "new")
	writeFile(t, filepath.Join(build, "generated", "A.kt"), "new")
	writeFile(t, filepath.Join(build, "generated", "B.kt"), "new")
	var classes, generated int
	scanBuildDir(build, project, time.Time{}, Snapshot{}, c, nil, &classes, &generated)
	all := c.fallbackCollector(nil)
	all.collectFallback(nil)
	if err := os.Rename(project, project+"-new"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(project+"-old", project); err != nil {
		t.Fatal(err)
	}
	if len(c.artifacts) != 2 || !containsArtifact(c.artifacts, "JAR", "app/build/libs/extra.jar") {
		t.Errorf("incomplete original build: %+v", c.artifacts)
	}
	if classes != 2 || generated != 1 {
		t.Errorf("counts from a different checkout: classes %d, generated %d", classes, generated)
	}
	if meta := all.finishScan(); meta.Discovered != 3 || meta.ErrorCount != 0 || len(all.artifacts) != 3 {
		t.Errorf("incomplete unscoped search: %+v, %+v", meta, all.artifacts)
	}
}

func TestLinkedBuildCountsDuringCheckoutReplacement(t *testing.T) {
	for _, absolute := range []bool{false, true} {
		project := filepath.Join(t.TempDir(), "project")
		output := filepath.Join(project, "output")
		writeFile(t, filepath.Join(output, "classes", "Original.class"), "java")
		writeFile(t, filepath.Join(output, "generated", strings.Repeat("d/", 20), "Generated.kt"), "kotlin")
		writeFile(t, filepath.Join(output, "libs", "original.jar"), "original")
		target := "output"
		if absolute {
			target = project + string(filepath.Separator) + "." + string(filepath.Separator) + "output"
		}
		build := filepath.Join(project, "build")
		if err := os.Symlink(target, build); err != nil {
			t.Skip(err)
		}
		c := newArtifactCollector(project)
		c.pinHints()
		t.Cleanup(c.closeHints)
		if err := os.Rename(project, project+"-old"); err != nil {
			t.Skip(err)
		}
		writeFile(t, filepath.Join(output, "libs", "other.jar"), "replacement")
		var classes, generated int
		scanBuildDir(build, project, time.Time{}, Snapshot{}, c, nil, &classes, &generated)
		all := c.fallbackCollector(nil)
		all.collectFallback(nil)
		if classes != 1 || generated != 1 || len(all.artifacts) != 1 || all.artifacts[0].Path != "build/libs/original.jar" {
			t.Fatalf("incorrect linked outputs for %q: classes %d, generated %d, artifacts %+v", target, classes, generated, all.artifacts)
		}
	}
}

func TestRemappedAssemblyUsesProjectOutputAlias(t *testing.T) {
	for _, absolute := range []bool{false, true} {
		project := t.TempDir()
		target := filepath.Join(project, "actual")
		if err := os.Mkdir(target, 0700); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(project, "shared", "apk", "app.apk"), "apk")
		if err := os.Symlink("actual", filepath.Join(project, "build")); err != nil {
			t.Skip(err)
		}
		alias := "../shared"
		if absolute {
			alias = filepath.Join(project, "shared")
		}
		if err := os.Symlink(alias, filepath.Join(target, "outputs")); err != nil {
			t.Skip(err)
		}
		got := FindGeneratedOrAvailable(project, time.Now(), Capture(project), nil, []string{"remapped"})
		if got.Metadata.ErrorCount != 0 || len(got.Artifacts) != 1 || got.Artifacts[0].Path != "build/outputs/apk/app.apk" {
			t.Fatalf("lost linked output during unscoped retry: %+v", got)
		}
	}

}

func TestRemappedAssemblySkipsNonDirectoryBuildLinks(t *testing.T) {
	project := t.TempDir()
	writeFile(t, filepath.Join(project, "app", "build", "libs", "app.jar"), "app")
	for _, target := range []string{"missing", "file"} {
		module := filepath.Join(project, target)
		if err := os.Mkdir(module, 0700); err != nil {
			t.Fatal(err)
		}
		if target == "file" {
			writeFile(t, filepath.Join(module, target), "regular file")
		}
		if err := os.Symlink(target, filepath.Join(module, "build")); err != nil {
			t.Skip(err)
		}
	}
	real := filepath.Join(project, "other", "real")
	if err := os.MkdirAll(real, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(project, "other", "build")); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink("missing", filepath.Join(real, "outputs")); err != nil {
		t.Skip(err)
	}
	got := FindGeneratedOrAvailable(project, time.Now(), Capture(project), nil, []string{"remapped"})
	if got.Metadata.ErrorCount != 0 || len(got.Artifacts) != 1 || got.Artifacts[0].Path != "app/build/libs/app.jar" {
		t.Fatalf("unrelated link hid the only output: %+v", got)
	}
}

func TestRemappedAssemblyWithNativeModuleName(t *testing.T) {
	project := t.TempDir()
	module := "app-\xff"
	if filepath.Separator == '\\' {
		t.Skip("Windows uses UTF-16 names")
	}
	if err := os.Mkdir(filepath.Join(project, module), 0700); err != nil {
		t.Skip(err)
	}
	if _, err := os.Stat(filepath.Join(project, module)); err != nil {
		t.Skip(err)
	}
	output := module + "/build/libs/app.jar"
	writeFile(t, filepath.Join(project, output), "jar")
	got := FindGeneratedOrAvailable(project, time.Now(), Capture(project), nil, []string{"remapped"})
	if got.Metadata.ErrorCount != 0 || len(got.Artifacts) != 1 || got.Artifacts[0].Path != output {
		t.Fatalf("lost native module name: %+v", got)
	}
}

func TestRemappedRetryRejectsReplacedBuild(t *testing.T) {
	for _, mode := range []string{"temporary", "permanent"} {
		t.Run(mode, func(t *testing.T) {
			project := t.TempDir()
			build := filepath.Join(project, "app", "build")
			writeFile(t, filepath.Join(build, "libs", "original.jar"), "original")
			writeFile(t, filepath.Join(build, "outputs", "apk", "second.apk"), "app")
			c := newArtifactCollector(project)
			c.pinHints()
			defer c.closeHints()
			c.withRetryBuild(build, func() {
				if err := os.Rename(build, build+"-old"); err != nil {
					t.Skip(err)
				}
				writeFile(t, filepath.Join(build, "libs", "replacement.jar"), "other")
				c.scanAvailableOutputs(build, nil, nil)
				if mode == "temporary" {
					if err := os.Rename(build, build+"-new"); err != nil {
						t.Fatal(err)
					}
					if err := os.Rename(build+"-old", build); err != nil {
						t.Fatal(err)
					}
				}
			})
			if len(c.artifacts) != 2 || !containsArtifact(c.artifacts, "JAR", "app/build/libs/original.jar") ||
				!containsArtifact(c.artifacts, "APK", "app/build/outputs/apk/second.apk") {
				t.Fatalf("retry lost the original outputs: %+v", c.artifacts)
			}
			if (c.metadata.ErrorCount > 0) != (mode == "permanent") {
				t.Fatalf("unexpected identity check result: %+v", c.metadata)
			}
		})
	}
}

func TestRemappedRetryFollowsChainedProjectAlias(t *testing.T) {
	project := t.TempDir()
	build := filepath.Join(project, "build")
	writeFile(t, filepath.Join(project, "shared", "apk", "app.apk"), "app")
	if err := os.Mkdir(build, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../shared", filepath.Join(build, "alias")); err != nil {
		t.Skip(err)
	}
	for _, target := range []string{"alias", filepath.Join(build, "alias")} {
		outputs := filepath.Join(build, "outputs")
		if err := os.Symlink(target, outputs); err != nil {
			t.Skip(err)
		}
		got := FindGeneratedOrAvailable(project, time.Now(), Capture(project), nil, []string{"remapped"})
		if got.Metadata.ErrorCount != 0 || len(got.Artifacts) != 1 || got.Artifacts[0].Path != "build/outputs/apk/app.apk" {
			t.Fatalf("lost project output through %q: %+v", target, got)
		}
		if err := os.Remove(outputs); err != nil {
			t.Fatal(err)
		}
	}
}

const searchOnlyHandle = searchOnlyLinks || runtime.GOOS == "aix" || runtime.GOOS == "solaris" || runtime.GOOS == "illumos"

func TestRemappedRetryThroughSearchOnlyBuild(t *testing.T) {
	project := t.TempDir()
	build := filepath.Join(project, "app", "build")
	const jar = "app/build/libs/app.jar"
	writeFile(t, filepath.Join(project, jar), "original")
	if err := os.Chmod(build, 0111); err != nil {
		t.Skip(err)
	}
	defer os.Chmod(build, 0700)
	if _, err := os.ReadDir(build); !os.IsPermission(err) {
		t.Skip("requires a searchable directory without read access")
	}

	got := FindGeneratedOrAvailable(project, time.Now(), Capture(project), nil, []string{"remapped"})
	if !searchOnlyHandle {
		c := newArtifactCollector(project)
		c.pinHints()
		defer c.closeHints()
		c.collectFallback(nil)
		if c.metadata.ErrorCount == 0 || len(c.artifacts) != 1 || !containsArtifact(c.artifacts, "JAR", jar) || len(got.Artifacts) != 0 {
			t.Fatalf("unverified missing siblings: %+v, %+v, %+v", c.artifacts, c.metadata, got)
		}
	} else if got.Metadata.ErrorCount != 0 || len(got.Artifacts) != 1 || got.Artifacts[0].Path != jar {
		t.Fatalf("lost the only accessible output: %+v", got)
	}

	t.Run("temporary replacement", func(t *testing.T) {
		const bundle = "app/build/libs/sub/Kit.framework"
		writeFile(t, filepath.Join(project, bundle, "Versions/A/Kit"), "binary")
		c := newArtifactCollector(project)
		c.pinHints()
		defer c.closeHints()
		c.withRetryBuild(build, func() {
			if err := os.Rename(build, build+"-old"); err != nil {
				t.Skip(err)
			}
			defer os.Chmod(build+"-old", 0700)
			writeFile(t, filepath.Join(build, "libs", "other.jar"), "replacement")
			c.scanAvailableOutputs(build, nil, nil)
			if err := os.Rename(build, build+"-new"); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(build+"-old", build); err != nil {
				t.Fatal(err)
			}
		})
		if !searchOnlyHandle {
			if c.metadata.ErrorCount == 0 || len(c.artifacts) != 0 {
				t.Fatalf("accepted a replacement build: %+v, %+v", c.artifacts, c.metadata)
			}
			return
		}
		if c.metadata.ErrorCount != 0 || len(c.artifacts) != 2 || !containsArtifact(c.artifacts, "JAR", jar) ||
			!containsArtifact(c.artifacts, "FRAMEWORK", bundle) {
			t.Fatalf("lost the original build: %+v, %+v", c.artifacts, c.metadata)
		}
	})
}

func TestSearchOnlyBuildWithRegularOutputPrefix(t *testing.T) {
	project := t.TempDir()
	build := filepath.Join(project, "app", "build")
	writeFile(t, filepath.Join(build, "libs/app.jar"), "original")
	writeFile(t, filepath.Join(build, "outputs"), "file")
	if err := os.Chmod(build, 0111); err != nil {
		t.Skip(err)
	}
	defer os.Chmod(build, 0700)
	if _, err := os.ReadDir(build); !os.IsPermission(err) {
		t.Skip("requires a searchable directory without read access")
	}
	got := FindGeneratedOrAvailable(project, time.Now(), Capture(project), nil, []string{"remapped"})
	if !searchOnlyHandle {
		if got.Metadata.ErrorCount == 0 || len(got.Artifacts) != 0 {
			t.Fatalf("accepted an unverified prefix: %+v", got)
		}
	} else if got.Metadata.ErrorCount != 0 || len(got.Artifacts) != 1 || got.Artifacts[0].Path != "app/build/libs/app.jar" {
		t.Fatalf("a regular file hid the only artifact: %+v", got)
	}
}

func TestSearchOnlyBuildCannotHideSecondOutput(t *testing.T) {
	for _, link := range []string{"../../shared", "inside", "absolute", "unverified"} {
		t.Run(link, func(t *testing.T) {
			project := t.TempDir()
			build := filepath.Join(project, "app", "build")
			writeFile(t, filepath.Join(build, "libs/app.jar"), "original")
			target := link
			output := filepath.Join(project, "shared")
			switch link {
			case "inside":
				output = filepath.Join(build, link)
			case "absolute":
				target = output
			case "unverified":
				target = t.TempDir()
				output = target
			}
			writeFile(t, filepath.Join(output, "apk/app.apk"), "apk")
			if err := os.Symlink(target, filepath.Join(build, "outputs")); err != nil {
				t.Skip(err)
			}
			if err := os.Chmod(build, 0111); err != nil {
				t.Skip(err)
			}
			defer os.Chmod(build, 0700)
			if _, err := os.ReadDir(build); !os.IsPermission(err) {
				t.Skip("requires a searchable directory without read access")
			}
			c := newArtifactCollector(project)
			c.pinHints()
			defer c.closeHints()
			c.collectFallback(nil)
			if link == "unverified" || !searchOnlyLinks {
				if c.metadata.ErrorCount == 0 || len(c.artifacts) != 1 || !containsArtifact(c.artifacts, "JAR", "app/build/libs/app.jar") {
					t.Fatalf("unsafe alias did not invalidate uniqueness: %+v, %+v", c.artifacts, c.metadata)
				}
			} else if len(c.artifacts) != 2 || !containsArtifact(c.artifacts, "APK", "app/build/outputs/apk/app.apk") {
				t.Fatalf("incomplete search: %+v, %+v", c.artifacts, c.metadata)
			}
			got := FindGeneratedOrAvailable(project, time.Now(), Capture(project), nil, []string{"remapped"})
			if len(got.Artifacts) != 0 {
				t.Fatalf("incomplete scan selected a unique output: %+v", got)
			}
		})
	}
}

func TestRegularOutputPrefixDoesNotHideRemappedJar(t *testing.T) {
	for _, kind := range []string{"file", "link to file"} {
		t.Run(kind, func(t *testing.T) {
			project := t.TempDir()
			build := filepath.Join(project, "app/build")
			writeFile(t, filepath.Join(build, "libs/app.jar"), "jar")
			if kind == "file" {
				writeFile(t, filepath.Join(build, "outputs"), "file")
			} else {
				writeFile(t, filepath.Join(build, "plain"), "file")
				if err := os.Symlink("plain", filepath.Join(build, "outputs")); err != nil {
					t.Skip(err)
				}
			}
			got := FindGeneratedOrAvailable(project, time.Now(), Capture(project), nil, []string{"remapped"})
			if len(got.Artifacts) != 1 || got.Artifacts[0].Path != "app/build/libs/app.jar" || got.Metadata.ErrorCount != 0 {
				t.Fatalf("expected the only available JAR: %+v", got)
			}
		})
	}
}

func TestKotlinClassesUnderSearchOnlyBuild(t *testing.T) {
	project := t.TempDir()
	build := filepath.Join(project, "app/build")
	writeFile(t, filepath.Join(build, "tmp/kotlin-classes/App.class"), "bytecode")
	if err := os.Chmod(build, 0111); err != nil {
		t.Skip(err)
	}
	defer os.Chmod(build, 0700)
	if _, err := os.ReadDir(build); !os.IsPermission(err) {
		t.Skip("requires search-only access")
	}
	c := newArtifactCollector(project)
	c.pinHints()
	defer c.closeHints()
	if got := c.countChangedFiles(filepath.Join(build, "tmp/kotlin-classes"), time.Time{}, false, false, nil, true); got != 1 {
		t.Fatalf("got %d classes through a searchable build", got)
	}
}
