package artifacts

import (
	"io/fs"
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
	writeFile(t, filepath.Join(project, "shared", "apk", "sibling.apk"), "jar")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../shared", filepath.Join(target, "outputs")); err != nil {
		t.Skip(err)
	}
	writeFile(t, filepath.Join(target, "libs", "app.jar"), "jar")
	if err := os.Symlink(parent, alias); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink(target, filepath.Join(project, "build")); err != nil {
		t.Skip(err)
	}
	got := FindAvailableWithMetadata(filepath.Join(alias, "project"), []string{"unrelated.jar"})
	if got.Metadata.ErrorCount != 0 || len(got.Artifacts) != 2 || !containsArtifact(got.Artifacts, "JAR", "build/libs/app.jar") || !containsArtifact(got.Artifacts, "APK", "build/outputs/apk/sibling.apk") {
		t.Fatalf("lost linked output under checkout alias: %+v", got)
	}
}

func TestLinkedBuildRetainsProjectOutputAliases(t *testing.T) {
	for _, absolute := range []bool{false, true} {
		project := t.TempDir()
		module := filepath.Join(project, "app")
		target := filepath.Join(module, "real-build")
		if err := os.MkdirAll(target, 0700); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(module, "shared", "apk", "app.apk"), "apk")
		if err := os.Symlink("../shared", filepath.Join(target, "outputs")); err != nil {
			t.Skip(err)
		}
		link := "real-build"
		if absolute {
			link = target
		}
		if err := os.Symlink(link, filepath.Join(module, "build")); err != nil {
			t.Skip(err)
		}
		hints := []string{"unrelated.jar"}
		available := FindAvailableWithMetadata(project, hints)
		generated := FindGeneratedWithMetadata(project, time.Time{}, Snapshot{}, hints)
		for _, got := range []AvailableResult{available, {Artifacts: generated.Artifacts, Metadata: generated.Metadata}} {
			if got.Metadata.ErrorCount != 0 || len(got.Artifacts) != 1 || got.Artifacts[0].Path != "app/build/outputs/apk/app.apk" {
				t.Fatalf("lost project output under %q: %+v", link, got)
			}
		}
	}
}

func TestRelativeBuildLinkKeepsOriginalCheckout(t *testing.T) {
	project := filepath.Join(t.TempDir(), "app")
	build := filepath.Join(project, "build")
	archive := filepath.Join(project, "out", "libs", "app.jar")
	writeFile(t, archive, "old")
	writeFile(t, filepath.Join(project, "out", "distributions", "original.zip"), "zip")
	writeFile(t, filepath.Join(project, "out", "libs", "extra.jar"), "extra")
	if err := os.Symlink("out", build); err != nil {
		t.Skip(err)
	}
	classes := filepath.Join(build, "tmp", "kotlin-classes")
	writeFile(t, filepath.Join(classes, "Original.class"), "original")
	c := newArtifactCollector(project)
	c.pinHints()
	defer c.closeHints()
	if err := os.Rename(project, project+"-old"); err != nil {
		t.Skip(err)
	}
	writeFile(t, archive, "replacement")
	if err := os.Symlink("out", build); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(classes, "Other.class"), "other")
	writeFile(t, filepath.Join(classes, "Another.class"), "another")
	var changed, generated int
	// Keep the generated scan from supplying files to the availability check.
	scanBuildDir(build, project, time.Time{}, Snapshot{}, c.fallbackCollector(nil), nil, &changed, &generated)
	if changed != 1 {
		t.Errorf("counted classes in a different checkout: %d", changed)
	}
	scanAvailableBuildDir(build, project, c, nil)
	if err := os.Rename(project, project+"-other"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(project+"-old", project); err != nil {
		t.Fatal(err)
	}
	c.finishScan()
	if len(c.artifacts) != 3 || !containsArtifact(c.artifacts, "JAR", "build/libs/app.jar") ||
		!containsArtifact(c.artifacts, "ZIP", "build/distributions/original.zip") ||
		!containsArtifact(c.artifacts, "JAR", "build/libs/extra.jar") {
		t.Fatalf("incomplete original checkout: %+v", c.artifacts)
	}
	for _, a := range c.artifacts {
		if a.Path == "build/libs/app.jar" && a.SizeBytes != 3 {
			t.Fatalf("used a different checkout: %+v", c.artifacts)
		}
	}
}

func TestUnverifiedWalkErrorHidesChildName(t *testing.T) {
	project := t.TempDir()
	build := filepath.Join(project, "build")
	if err := os.Mkdir(build, 0700); err != nil {
		t.Fatal(err)
	}
	external := t.TempDir()
	hidden := filepath.Join(external, "apk", "private-variant")
	if err := os.MkdirAll(hidden, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, filepath.Join(build, "outputs")); err != nil {
		t.Skip(err)
	}
	if err := os.Chmod(hidden, 0); err != nil {
		t.Skip(err)
	}
	defer os.Chmod(hidden, 0700)
	if _, err := os.ReadDir(hidden); err == nil {
		t.Skip("test needs an unreadable directory")
	}
	got := FindAvailableWithMetadata(project, []string{"unrelated.jar"})
	if got.Metadata.ErrorCount == 0 || strings.Contains(strings.Join(got.Metadata.Errors, " "), "private-variant") {
		t.Fatalf("unsafe diagnostics: %+v", got.Metadata)
	}
}

func TestBuildTargetThroughVolumeAlias(t *testing.T) {
	for _, relative := range []bool{false, true} {
		base := t.TempDir()
		project := filepath.Join(base, "project")
		if err := os.Mkdir(project, 0700); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(base, "external")
		writeFile(t, filepath.Join(target, "shared", "apk", "app.apk"), "apk")
		if err := os.Symlink(filepath.Join(target, "shared"), filepath.Join(target, "outputs")); err != nil {
			t.Skip(err)
		}
		if err := os.Symlink(target, filepath.Join(project, "volume")); err != nil {
			t.Skip(err)
		}
		link := filepath.Join(project, "volume")
		if relative {
			link = filepath.Join("..", "external")
		}
		if err := os.Symlink(link, filepath.Join(project, "build")); err != nil {
			t.Skip(err)
		}
		got := FindAvailableWithMetadata(project, []string{"unrelated.jar"})
		if len(got.Artifacts) != 1 || got.Artifacts[0].Path != "build/outputs/apk/app.apk" || got.Metadata.ErrorCount != 0 {
			t.Errorf("linked build %q: %+v", link, got)
		}
	}
}

func TestBoundBuildTargetSurvivesLinkChange(t *testing.T) {
	project := t.TempDir()
	build := filepath.Join(project, "build")
	writeFile(t, filepath.Join(project, "one", "libs", "app.jar"), "one")
	writeFile(t, filepath.Join(project, "two", "libs", "app.jar"), "replacement")
	if err := os.Symlink("one", build); err != nil {
		t.Skip(err)
	}
	writeFile(t, filepath.Join(project, "one/shared/apk/app.apk"), "apk")
	writeFile(t, filepath.Join(project, "two/shared/apk/app.apk"), "replacement")
	if err := os.Symlink(filepath.Join(build, "shared"), filepath.Join(project, "one", "outputs")); err != nil {
		t.Skip(err)
	}
	c := newArtifactCollector(project)
	c.pinHints()
	defer c.closeHints()
	closeLink, _ := c.bindBuildLink(build)
	if closeLink == nil {
		t.Fatal("build link was not bound")
	}
	defer closeLink()
	if err := os.Remove(build); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("two", build); err != nil {
		t.Fatal(err)
	}
	entry, err := os.Lstat(filepath.Join(build, "libs", "app.jar"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.rootedEntry(filepath.Join(build, "libs", "app.jar"), fs.FileInfoToDirEntry(entry))
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("lost the pinned archive")
	}
	defer got.hint.close()
	if got.hint.info.Size() != 3 {
		t.Fatalf("reported replacement archive of size %d", got.hint.info.Size())
	}
	root, rel, err := c.artifactLocation(filepath.Join(build, "outputs/apk/app.apk"))
	if err != nil {
		t.Fatal(err)
	}
	info, err := root.Lstat(rel)
	if err != nil || info.Size() != 3 {
		t.Fatalf("logical build alias reached a replacement: %v, %v", info, err)
	}
}

func TestBuildTargetWithParentStepAfterAlias(t *testing.T) {
	if filepath.Separator == '\\' {
		t.Skip("requires Unix path resolution")
	}
	project := t.TempDir()
	for _, rel := range []string{"sub/deeper", "sub/real-build", "real-build"} {
		if err := os.MkdirAll(filepath.Join(project, rel), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for path, target := range map[string]string{"hop": "sub/deeper", "build": "hop/../real-build", "sub/real-build/outputs": "../shared"} {
		if err := os.Symlink(target, filepath.Join(project, path)); err != nil {
			t.Skip(err)
		}
	}
	writeFile(t, filepath.Join(project, "sub/shared/apk/app.apk"), "apk")
	got := FindAvailableWithMetadata(project, []string{"unrelated.jar"})
	if got.Metadata.ErrorCount != 0 || len(got.Artifacts) != 1 || !containsArtifact(got.Artifacts, "APK", "build/outputs/apk/app.apk") {
		t.Fatalf("lost the resolved build's sibling output: %+v", got)
	}
}

func TestArtifactLookupKeepsSelectedBuildAfterRename(t *testing.T) {
	project := t.TempDir()
	target := filepath.Join(project, "real")
	writeFile(t, filepath.Join(target, "libs/app.jar"), "jar")
	writeFile(t, filepath.Join(target, "shared/apk/app.apk"), "apk")
	writeFile(t, filepath.Join(target, "shared/kotlin-classes/App.class"), "cls")
	for name, alias := range map[string]string{"outputs": "../real/./shared", "tmp": "../build/shared"} {
		if err := os.Symlink(alias, filepath.Join(target, name)); err != nil {
			t.Skip(err)
		}
	}
	build := filepath.Join(project, "build")
	if err := os.Symlink("real", build); err != nil {
		t.Skip(err)
	}
	before := Capture(project)
	writeFile(t, filepath.Join(target, "shared/kotlin-classes/New.class"), "new")
	c := newArtifactCollector(project)
	c.pinHints()
	defer c.closeHints()
	link, err := c.openBuildLink("build", "real")
	if err != nil {
		t.Fatal(err)
	}
	defer link.close()
	link.dir = build
	c.linkedBuild = link
	root, rel, err := c.artifactLocation(filepath.Join(build, "libs/app.jar"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(target, target+"-old"); err != nil {
		t.Skip(err)
	}
	writeFile(t, filepath.Join(target, "libs/app.jar"), "replacement")
	info, err := root.Lstat(rel)
	if err != nil || info.Size() != 3 {
		t.Fatalf("did not keep original output: %v, %v", info, err)
	}
	for _, path := range []string{"outputs/apk/app.apk", "tmp/kotlin-classes/App.class"} {
		_, suffix, _ := strings.Cut(path, "/")
		writeFile(t, filepath.Join(target, "shared", suffix), "replacement")
		root, rel, err := c.artifactLocation(filepath.Join(build, path))
		if err != nil {
			t.Fatal(err)
		}
		info, err := root.Lstat(rel)
		if err != nil || info.Size() != 3 {
			t.Errorf("lost the selected build for %q: %v, %v", path, info, err)
		}
	}
	classes := filepath.Join(build, "tmp", "kotlin-classes")
	writeFile(t, filepath.Join(classes, "Replacement.class"), "other")
	writeFile(t, filepath.Join(classes, "Second.class"), "other")
	got := c.countChangedFiles(classes, time.Time{}, before.Captured, false, before.ClassEntries, true)
	if got != 1 {
		t.Fatalf("expected only New.class from the selected build, got %d changed classes", got)
	}
}

func TestAbsoluteBuildTargetUsesVerifiedCheckoutName(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "project")
	alias := filepath.Join(base, "alias")
	archive := filepath.Join(project, "out", "libs", "app.jar")
	writeFile(t, archive, "jar")
	real, err := filepath.EvalSymlinks(project)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(project, alias); err != nil {
		t.Skip(err)
	}
	c := newArtifactCollector(alias)
	c.pinHints()
	defer c.closeHints()
	if c.hintRoot == nil {
		t.Fatal("could not open checkout alias")
	}
	if err := os.Rename(project, project+"-old"); err != nil {
		t.Skip(err)
	}
	writeFile(t, archive, "replacement")
	sep := string(filepath.Separator)
	target := filepath.Dir(real) + sep + "." + sep + filepath.Base(real) + sep + "." + sep + "out"
	link, err := c.openBuildLink("build", target)
	if err != nil {
		t.Fatal(err)
	}
	defer link.close()
	info, err := link.root.Stat("libs/app.jar")
	if err != nil || info.Size() != 3 {
		t.Fatalf("did not keep original build directory: %v, %v", info, err)
	}
}

func TestLinkedOutputWithParentStepAfterAlias(t *testing.T) {
	if filepath.Separator == '\\' {
		t.Skip("requires Unix path resolution")
	}
	for _, mode := range []string{"relative", "absolute hop", "absolute outputs", "hop inside build"} {
		project := t.TempDir()
		for _, dir := range []string{"real-build", "sub/deeper"} {
			if err := os.MkdirAll(filepath.Join(project, dir), 0700); err != nil {
				t.Fatal(err)
			}
		}
		hop, dest, outputs := "hop", "sub/deeper", "../hop/../shared"
		switch mode {
		case "absolute hop":
			dest = filepath.Join(project, dest)
		case "absolute outputs":
			outputs = project + "/hop/../shared"
		case "hop inside build":
			hop, dest, outputs = "real-build/hop", "../sub/deeper", "hop/../shared"
		}
		for path, target := range map[string]string{"build": "real-build", "real-build/outputs": outputs, hop: dest} {
			if err := os.Symlink(target, filepath.Join(project, path)); err != nil {
				t.Skip(err)
			}
		}
		writeFile(t, filepath.Join(project, "sub/shared/apk/app.apk"), "apk")
		writeFile(t, filepath.Join(project, "shared/apk/app.apk"), "wrong file")
		got := FindAvailableWithMetadata(project, []string{"unrelated.jar"})
		if got.Metadata.ErrorCount != 0 || len(got.Artifacts) != 1 || got.Artifacts[0].Path != "build/outputs/apk/app.apk" || got.Artifacts[0].SizeBytes != 3 {
			t.Errorf("wrong output for %s: %+v", mode, got)
		}
	}
}

func TestBuildTargetInDistinctCaseVariantCheckout(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "checkout")
	other := filepath.Join(base, "CHECKOUT")
	writeFile(t, filepath.Join(project, "out", "app.jar"), "wrong")
	if err := os.Mkdir(other, 0700); os.IsExist(err) {
		t.Skip("requires case-sensitive directories")
	} else if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(other, "out", "app.jar"), "jar")
	c := newArtifactCollector(project)
	c.pinHints()
	defer c.closeHints()
	link, err := c.openBuildLink("build", filepath.Join(other, "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer link.close()
	info, err := link.root.Stat("app.jar")
	if err != nil || info.Size() != 3 {
		t.Fatalf("case-only match selected a different checkout: %v, %v", info, err)
	}
}

func TestCaseVariantBuildCannotReopenReplacedCheckout(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "project")
	alias := filepath.Join(base, "alias")
	writeFile(t, filepath.Join(project, "out/app.jar"), "jar")
	if err := os.Symlink(project, alias); err != nil {
		t.Skip(err)
	}
	c := newArtifactCollector(alias)
	c.pinHints()
	defer c.closeHints()
	if c.hintAlias == "" {
		t.Fatal("missing verified checkout name")
	}
	variant := filepath.Join(filepath.Dir(c.hintAlias), "PROJECT", "out")
	if err := os.Rename(project, project+"-old"); err != nil {
		t.Skip(err)
	}
	writeFile(t, filepath.Join(variant, "app.jar"), "replacement")
	link, err := c.openBuildLink("build", variant)
	if err == nil {
		defer link.close()
		info, statErr := link.root.Stat("app.jar")
		if statErr != nil || info.Size() != 3 {
			t.Fatalf("case-only prefix reopened the replacement: %v, %v", info, statErr)
		}
	} else if !os.IsPermission(err) {
		t.Fatalf("unexpected identity error: %v", err)
	}
}

func TestLinkedOutputsUnderSearchOnlyDirectory(t *testing.T) {
	project := t.TempDir()
	gate := filepath.Join(project, "gate")
	writeFile(t, filepath.Join(gate, "shared/apk/app.apk"), "apk")
	if err := os.Mkdir(filepath.Join(project, "real"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"build": "real", "real/outputs": "../gate/via", "gate/via": "shared"} {
		if err := os.Symlink(target, filepath.Join(project, name)); err != nil {
			t.Skip(err)
		}
	}
	if err := os.Chmod(gate, 0111); err != nil {
		t.Skip(err)
	}
	defer os.Chmod(gate, 0700)
	if _, err := os.ReadDir(gate); err == nil {
		t.Skip("requires a search-only directory")
	}
	got := FindAvailableWithMetadata(project, []string{"unrelated.jar"})
	if !searchOnlyLinks {
		if len(got.Artifacts) != 0 || got.Metadata.ErrorCount == 0 {
			t.Fatalf("failed to report an inaccessible output link: %+v", got)
		}
		return
	}
	if len(got.Artifacts) != 1 || got.Artifacts[0].Path != "build/outputs/apk/app.apk" {
		t.Fatalf("lost an accessible output: %+v", got)
	}
}

func TestCaseVariantOutputAfterBuildRename(t *testing.T) {
	for _, tc := range []struct {
		name     string
		absolute bool
	}{{"relative", false}, {"absolute", true}} {
		t.Run(tc.name, func(t *testing.T) {
			project := t.TempDir()
			build := filepath.Join(project, "build")
			target := filepath.Join(project, "real")
			variant := filepath.Join(project, "REAL")
			writeFile(t, filepath.Join(target, "shared/apk/app.apk"), "apk")
			writeFile(t, filepath.Join(target, "shared/kotlin-classes/App.class"), "cls")
			want := int64(3)
			wantClasses := 1
			if err := os.Mkdir(variant, 0700); err == nil {
				writeFile(t, filepath.Join(variant, "shared/apk/app.apk"), "distinct")
				want = 8
				wantClasses = 0 // ReAl is absent on a case-sensitive volume.
			} else if !os.IsExist(err) {
				t.Fatal(err)
			}
			if err := os.Symlink("real", build); err != nil {
				t.Skip(err)
			}
			if err := os.Symlink("../REAL/shared", filepath.Join(target, "outputs")); err != nil {
				t.Skip(err)
			}
			to := "../ReAl/shared"
			if tc.absolute {
				to = filepath.Join(project, "ReAl/shared")
			}
			if err := os.Symlink(to, filepath.Join(target, "tmp")); err != nil {
				t.Skip(err)
			}
			c := newArtifactCollector(project)
			c.pinHints()
			defer c.closeHints()
			link, err := c.openBuildLink("build", "real")
			if err != nil {
				t.Fatal(err)
			}
			defer link.close()
			link.dir, c.linkedBuild = build, link
			if err := os.Rename(target, target+"-old"); err != nil {
				t.Skip(err)
			}
			classes := filepath.Join(build, "tmp/kotlin-classes")
			if got := c.countChangedFiles(classes, time.Time{}, false, false, nil, true); got != wantClasses {
				t.Errorf("after rename, got %d Kotlin classes, want %d", got, wantClasses)
			}
			writeFile(t, filepath.Join(target, "shared/apk/app.apk"), "replacement")
			root, rel, err := c.artifactLocation(filepath.Join(build, "outputs/apk/app.apk"))
			if err != nil {
				t.Fatal(err)
			}
			info, err := root.Lstat(rel)
			if err != nil || info.Size() != want {
				t.Fatalf("wrong case-variant output, want %d bytes: %v, %v", want, info, err)
			}
		})
	}
}

func TestBuildKeepsBoundOutputLinks(t *testing.T) {
	project := t.TempDir()
	selected := filepath.Join(project, "real")
	writeFile(t, filepath.Join(selected, "first/apk/app.apk"), "apk")
	writeFile(t, filepath.Join(selected, "first/apk/Lib.framework/Lib"), "binary")
	writeFile(t, filepath.Join(selected, "other/apk/replacement.apk"), "replacement")
	build := filepath.Join(project, "build")
	if err := os.Symlink("real", build); err != nil {
		t.Skip(err)
	}
	for name, to := range map[string]string{"outputs": "first", "tmp": "missing"} {
		if err := os.Symlink(to, filepath.Join(selected, name)); err != nil {
			t.Skip(err)
		}
	}
	c := newArtifactCollector(project)
	c.pinHints()
	defer c.closeHints()
	link, err := c.openBuildLink("build", "real")
	if err != nil {
		t.Fatal(err)
	}
	defer link.close()
	link.dir, c.linkedBuild = build, link
	for _, name := range []string{"outputs", "tmp"} {
		path := filepath.Join(selected, name)
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("other", path); err != nil {
			t.Fatal(err)
		}
	}
	root, rel, err := c.artifactLocation(filepath.Join(build, "outputs/apk/app.apk"))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := root.Stat(rel); err != nil || got.Size() != 3 {
		t.Errorf("used retargeted output: %v, %v", got, err)
	}
	if _, _, err := c.artifactLocation(filepath.Join(build, "tmp/kotlin-classes")); !os.IsNotExist(err) {
		t.Errorf("lost original lookup failure: %v", err)
	}

	output := filepath.Join(build, "outputs/apk")
	hint := filepath.Join(output, "app.apk")
	scanArtifactRoot(output, project, time.Time{}, Snapshot{}, c, []string{hint})
	if len(c.artifacts) != 2 || !containsArtifact(c.artifacts, "APK", "build/outputs/apk/app.apk") ||
		!containsArtifact(c.artifacts, "FRAMEWORK", "build/outputs/apk/Lib.framework") ||
		!c.isHintCoveredExact(hint) || c.metadata.ErrorCount != 0 {
		t.Fatalf("scan after retargeting outputs: %+v, coverage %v, errors %v", c.artifacts, c.coveredHints, c.metadata.Errors)
	}
}

func TestSearchOnlyOutputParentKeepsOriginalChildren(t *testing.T) {
	project := t.TempDir()
	build := filepath.Join(project, "build")
	if err := os.Symlink("real", build); err != nil {
		t.Skip(err)
	}
	writeFile(t, filepath.Join(project, "real", "outputs", "apk", "original.apk"), "original")
	paths := []string{"tmp/kotlin-classes/App.class", "outputs/apk/app.apk"}
	for _, path := range paths {
		writeFile(t, filepath.Join(project, "real", path), "old")
		parent := filepath.Join(build, filepath.Dir(filepath.Dir(path)))
		if err := os.Chmod(parent, 0111); err != nil {
			t.Skip(err)
		}
		defer os.Chmod(parent, 0700)
		if _, err := os.ReadDir(parent); !os.IsPermission(err) {
			t.Skip("requires a search-only directory")
		}
	}
	c := newArtifactCollector(project)
	c.pinHints()
	defer c.closeHints()
	link, err := c.openBuildLink("build", "real")
	if err != nil {
		t.Fatal(err)
	}
	defer link.close()
	link.dir = build
	c.linkedBuild = link
	for _, path := range paths {
		parent := filepath.Join(build, filepath.Dir(filepath.Dir(path)))
		if err := os.Rename(parent, parent+"-old"); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(parent+"-old", 0700)
		file := filepath.Join(build, path)
		writeFile(t, file, "replacement")
		root, rel, err := c.artifactLocation(file)
		if err != nil {
			t.Fatal(err)
		}
		got, err := root.ReadFile(rel)
		if err != nil || string(got) != "old" {
			t.Errorf("%s got %q, %v", path, got, err)
		}
	}
	scanArtifactRoot(filepath.Join(build, "outputs", "apk"), project, time.Time{}, Snapshot{}, c, nil)
	if !containsArtifact(c.artifacts, "APK", "build/outputs/apk/original.apk") || c.metadata.ErrorCount != 0 {
		t.Fatalf("lost an original APK during enumeration: %+v, %+v", c.artifacts, c.metadata)
	}
}
