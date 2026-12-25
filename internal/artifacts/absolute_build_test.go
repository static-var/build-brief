package artifacts

import (
	"os"
	"path/filepath"
	"testing"
)

// Inject link text for paths that cannot be stored as native symlinks.
func (c *artifactCollector) openBuildLink(rel, target string) (*linkedBuildRoot, error) {
	parents, err := c.buildLinkParents(rel)
	if err != nil {
		return nil, err
	}
	defer parents.close()
	return c.resolveBuildLink(rel, target, parents)
}

func TestAbsoluteBuildThroughDistinctCaseVariant(t *testing.T) {
	for _, tc := range []struct {
		name, project, variant, link string
	}{
		{"sibling link", "checkout", "CHECKOUT", "../gradle-cache/out"},
		{"ancestor", "module/project", "MODULE/project", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			project := filepath.Join(base, tc.project)
			other := filepath.Join(base, tc.variant)
			writeFile(t, filepath.Join(project, "out/libs/app.jar"), "wrong")
			if _, err := os.Stat(other); err == nil {
				t.Skip("requires case-sensitive directories")
			} else if !os.IsNotExist(err) {
				t.Fatal(err)
			}
			target := filepath.Join(other, "out")
			if tc.link != "" {
				if err := os.MkdirAll(other, 0700); err != nil {
					t.Fatal(err)
				}
				writeFile(t, filepath.Join(other, tc.link, "libs/app.jar"), "jar")
				if err := os.Symlink(tc.link, target); err != nil {
					t.Skip(err)
				}
			} else {
				writeFile(t, filepath.Join(target, "libs/app.jar"), "jar")
			}
			if err := os.Symlink(target, filepath.Join(project, "build")); err != nil {
				t.Skip(err)
			}
			got := FindAvailableWithMetadata(project, []string{"unrelated.jar"})
			if got.Metadata.ErrorCount != 0 || len(got.Artifacts) != 1 || got.Artifacts[0].Path != "build/libs/app.jar" || got.Artifacts[0].SizeBytes != 3 {
				t.Fatalf("lost the selected external build: %+v", got)
			}
		})
	}
}

func TestAbsoluteBuildParentStepKeepsPinnedCheckout(t *testing.T) {
	if filepath.Separator == '\\' {
		t.Skip("requires Unix path resolution")
	}
	base := t.TempDir()
	project := filepath.Join(base, "checkout")
	writeFile(t, filepath.Join(project, "out/libs/app.jar"), "jar")
	for _, name := range []string{"another", "aliases"} {
		if err := os.Mkdir(filepath.Join(base, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("../another", filepath.Join(base, "aliases", "hop")); err != nil {
		t.Skip(err)
	}
	c := newArtifactCollector(project)
	c.pinHints()
	defer c.closeHints()
	check := func(prefix string, replaced bool) {
		t.Helper()
		target := filepath.Join(base, prefix) + "/../checkout/out"
		link, err := c.openBuildLink("build", target)
		if replaced && os.IsPermission(err) {
			return
		}
		if err != nil {
			t.Fatalf("opening %q: %v", target, err)
		}
		defer link.close()
		info, err := link.root.Stat("libs/app.jar")
		if err != nil || info.Size() != 3 {
			t.Errorf("wrong checkout through %q: %v, %v", prefix, info, err)
		}
	}
	check("aliases/hop", false)
	if err := os.Rename(project, project+"-old"); err != nil {
		t.Skip(err)
	}
	writeFile(t, filepath.Join(project, "out/libs/app.jar"), "replacement")
	check("another", true)
	check("aliases/hop", true)
}

func TestAbsoluteBuildPreservesParentOfDeepCheckout(t *testing.T) {
	if filepath.Separator == '\\' {
		t.Skip("requires Unix path resolution")
	}
	base := t.TempDir()
	for range 20 {
		base = filepath.Join(base, "deep")
	}
	project := filepath.Join(base, "checkout")
	if err := os.MkdirAll(project, 0700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(base, "shared/libs/app.jar"), "jar")
	if err := os.Symlink("checkout//", filepath.Join(base, "hop")); err != nil {
		t.Skip(err)
	}
	c := newArtifactCollector(project)
	c.pinHints()
	defer c.closeHints()
	for _, target := range []string{project + "/../shared", base + "/hop/../shared"} {
		link, err := c.openBuildLink("build", target)
		if err != nil {
			t.Errorf("failed to follow %q: %v", target, err)
			continue
		}
		if !matchesRoot(link.root, filepath.Join(base, "shared")) {
			t.Errorf("wrong directory via %q", target)
		}
		link.close()
	}
}

func TestCheckoutAliasParentUsesPhysicalDirectory(t *testing.T) {
	if filepath.Separator == '\\' {
		t.Skip("requires Unix parent traversal")
	}
	base := t.TempDir()
	project := filepath.Join(base, "module", "project")
	real := filepath.Join(base, "MODULE", "PROJECT")
	writeFile(t, filepath.Join(base, "module/shared/wrong.jar"), "wrong")
	if err := os.Mkdir(filepath.Dir(real), 0700); os.IsExist(err) {
		t.Skip("requires case-sensitive directories")
	} else if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(real, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../MODULE/PROJECT", project); err != nil {
		t.Skip(err)
	}
	want := filepath.Join(base, "MODULE/shared")
	writeFile(t, filepath.Join(want, "app.jar"), "jar")
	c := newArtifactCollector(project)
	c.pinHints()
	defer c.closeHints()
	got, err := c.openAbsoluteBuild(project + "/../shared")
	if err != nil {
		t.Fatal(err)
	}
	defer got.Close()
	if !matchesRoot(got, want) {
		t.Fatal("parent step used the alias's parent")
	}
}

func TestLeaveCheckoutAcrossVolumeRoots(t *testing.T) {
	physical, alias := t.TempDir(), t.TempDir()
	project := filepath.Join(physical, "checkout")
	if err := os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(physical, "shared", "app.jar"), "original")
	writeFile(t, filepath.Join(alias, "shared", "app.jar"), "wrong volume")
	open := func(path string) *os.Root {
		t.Helper()
		root, err := os.OpenRoot(path)
		if err != nil {
			t.Fatal(err)
		}
		return root
	}
	// Model C:\checkout reached through D:\alias without requiring a second drive.
	c := newArtifactCollector(project)
	defer c.closeHints()
	c.hintRoot, c.hintAlias = open(project), project
	c.hintParents = buildParents{{root: open(physical), rel: "."}}
	walk := buildParents{{root: open(alias), rel: "."}, {root: c.hintRoot, rel: ".", borrowed: true}}
	defer walk.close()
	if err := walk.leaveCheckout(c); err != nil {
		t.Fatal(err)
	}
	got, err := walk[len(walk)-1].root.ReadFile(filepath.Join("shared", "app.jar"))
	if err != nil || string(got) != "original" {
		t.Fatalf("wrong volume after leaving checkout: %q, %v", got, err)
	}
}

func TestCaseVariantCheckoutMustBeDirectory(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "checkout")
	other := filepath.Join(base, "CHECKOUT")
	writeFile(t, filepath.Join(project, "out/libs/app.jar"), "jar")
	if _, err := os.Stat(other); err == nil {
		t.Skip("requires case-sensitive directories")
	}
	writeFile(t, filepath.Join(base, "replacement/out/libs/app.jar"), "wrong")
	if err := os.Symlink("replacement", other); err != nil {
		t.Skip(err)
	}
	c := newArtifactCollector(project)
	c.pinHints()
	defer c.closeHints()
	dir, err := c.openAbsoluteBuild(filepath.Join(other, "out"))
	if dir != nil {
		dir.Close()
	}
	if !os.IsPermission(err) {
		t.Fatalf("unexpected result for alternate checkout link: %v", err)
	}
}

func TestCheckoutAliasCrossesIntermediateVolume(t *testing.T) {
	base := localAliasTempDir(t)
	alias, physical := filepath.Join(base, "alias"), filepath.Join(base, "physical")
	project := filepath.Join(physical, "checkout")
	for _, dir := range []string{alias, project, filepath.Join(base, "other")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	// Model two drive roots. The absolute hop uses the host volume between them.
	open := func(path string) *os.Root {
		t.Helper()
		root, err := os.OpenRoot(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { root.Close() })
		return root
	}
	from := buildParents{{root: open(alias), rel: "."}}
	c := newArtifactCollector(project)
	c.hintRoot = open(project)
	c.hintParents = buildParents{{root: open(physical), rel: "."}}
	hop := filepath.Join(base, "hop")
	if err := os.Symlink(project, hop); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink(hop, filepath.Join(alias, "via")); err != nil {
		t.Fatal(err)
	}
	if !c.resolvesCheckout(from, "via") {
		t.Fatal("lost the checkout through the intermediate volume")
	}
	if err := os.Remove(hop); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "other"), hop); err != nil {
		t.Fatal(err)
	}
	if c.resolvesCheckout(from, "via") {
		t.Fatal("accepted a redirected intermediate link")
	}
}

func TestCheckoutAliasRejectsMovedParent(t *testing.T) {
	if filepath.Separator != '/' {
		t.Skip("requires Unix directory renames")
	}
	base := t.TempDir()
	root, err := os.OpenRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	parents := buildParents{{root: root, rel: "."}}
	defer parents.close()
	for _, name := range []string{"checkout", "child", "other/checkout"} {
		if err := root.MkdirAll(name, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := root.Symlink("../checkout", "child/alias"); err != nil {
		t.Skip(err)
	}
	info, err := root.Stat("child")
	if err != nil {
		t.Fatal(err)
	}
	if err := parents.enter("child", info); err != nil {
		t.Fatal(err)
	}
	c := newArtifactCollector(filepath.Join(base, "checkout"))
	c.pinHints()
	defer c.closeHints()
	if !c.resolvesCheckout(parents, "alias") {
		t.Fatal("rejected the original checkout alias")
	}

	if err := root.Rename("child", "other/child"); err != nil {
		t.Fatal(err)
	}
	if err := root.Mkdir("child", 0700); err != nil {
		t.Fatal(err)
	}
	if c.resolvesCheckout(parents, "alias") {
		t.Fatal("followed the old parent of the moved alias directory")
	}
}

func TestReopenedBuildParentRejectsReplacement(t *testing.T) {
	base := t.TempDir()
	parent := filepath.Join(base, "parent")
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	info, err := root.Stat("parent")
	if err != nil {
		t.Fatal(err)
	}
	saved := buildParent{root: root, rel: "parent", info: info}
	if err := os.Rename(parent, parent+"-old"); err != nil {
		t.Skip(err)
	}
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(base, filepath.Join(parent, "link")); err != nil {
		t.Skip(err)
	}
	if _, link, err := saved.lookup("link"); !os.IsPermission(err) || link != "" {
		t.Fatalf("used replacement parent: %q, %v", link, err)
	}
}

func TestCheckoutLinkSpellings(t *testing.T) {
	if filepath.Separator != '/' {
		t.Skip("requires Unix parent steps")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(base, "source/project")
	alias := filepath.Join(base, "wrapper/checkout")
	variant := filepath.Join(base, "wrapper/CHECKOUT")
	writeFile(t, filepath.Join(project, "out/app.jar"), "original")
	writeFile(t, filepath.Join(base, "source/cache/app.jar"), "cache")
	if err := os.Mkdir(filepath.Dir(alias), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../source/project", alias); err != nil {
		t.Skip(err)
	}
	c := newArtifactCollector(alias)
	c.pinHints()
	defer c.closeHints()
	check := func(target, expected string) {
		t.Helper()
		dir, err := c.openAbsoluteBuild(target)
		if err != nil {
			t.Errorf("%q: %v", target, err)
			return
		}
		defer dir.Close()
		if !matchesRoot(dir, expected) {
			t.Errorf("wrong build for %q", target)
		}
	}
	if _, err := os.Lstat(variant); os.IsNotExist(err) {
		writeFile(t, filepath.Join(variant, "out/app.jar"), "distinct")
		check(variant+"/out", variant+"/out")
		if err := os.Remove(alias); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(project, alias); err != nil {
			t.Fatal(err)
		}
		check(variant+"/out", variant+"/out")
		upper := filepath.Join(base, "source/PROJECT")
		if err := os.Symlink("project", upper); err != nil {
			t.Fatal(err)
		}
		check(upper+"/out", project+"/out")
		if err := os.Remove(upper); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(project+"/./", upper); err != nil {
			t.Fatal(err)
		}
		check(upper+"/../cache", filepath.Join(base, "source/cache"))
		if err := os.Remove(upper); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("../wrapper/checkout", upper); err != nil {
			t.Fatal(err)
		}
		check(upper+"/out", project+"/out")
	} else {
		check(variant+"/../cache", filepath.Join(base, "source/cache"))
	}
	if err := os.Rename(filepath.Dir(project), filepath.Join(base, "old")); err != nil {
		t.Skip(err)
	}
	writeFile(t, filepath.Join(base, "other/project/out/app.jar"), "wrong")
	if err := os.Symlink("other", filepath.Dir(project)); err != nil {
		t.Fatal(err)
	}
	check(alias+"/out", filepath.Join(base, "old/project/out"))
	if dir, err := c.openAbsoluteBuild(alias + "/../cache"); !os.IsPermission(err) {
		if dir != nil {
			dir.Close()
		}
		t.Errorf("used unverified physical parent: %v", err)
	}
}

func TestCheckoutCannotMoveIntoReplacementParent(t *testing.T) {
	if filepath.Separator != '/' {
		t.Skip("requires Unix parent steps")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(base, "parent")
	project := filepath.Join(parent, "checkout")
	writeFile(t, filepath.Join(project, "original.jar"), "original")
	if err := os.Symlink("hop", filepath.Join(project, "build")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../shared", filepath.Join(project, "hop")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(parent, "shared/app.jar"), "original")
	c := newArtifactCollector(project)
	c.pinHints()
	defer c.closeHints()
	if err := os.Rename(parent, parent+"-old"); err != nil {
		t.Skip(err)
	}
	writeFile(t, filepath.Join(parent, "shared/app.jar"), "replacement")
	if err := os.Rename(filepath.Join(parent+"-old", "checkout"), project); err != nil {
		t.Fatal(err)
	}
	dir, err := c.openAbsoluteBuild(project + "/../shared")
	if dir != nil {
		dir.Close()
	}
	if !os.IsPermission(err) {
		t.Errorf("accepted the replacement parent: %v", err)
	}
	for _, target := range []string{"../shared", "hop"} {
		link, err := c.openBuildLink("build", target)
		if link != nil {
			link.close()
		}
		if !os.IsPermission(err) {
			t.Errorf("accepted the replacement parent through %q: %v", target, err)
		}
	}
	writeFile(t, filepath.Join(parent, "shared/libs/app.jar"), "replacement")
	scanAvailableBuildDir(filepath.Join(project, "build"), project, c, nil)
	if len(c.artifacts) != 0 || c.metadata.ErrorCount != 1 {
		t.Errorf("expected one rejected link and no output: %+v, %+v", c.metadata, c.artifacts)
	}
}

func TestDistinctVariantRequiresCurrentCheckout(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(base, "checkout")
	other := filepath.Join(base, "CHECKOUT")
	for _, name := range []string{"original", "replacement", "CHECKOUT"} {
		writeFile(t, filepath.Join(base, name, "out/app.jar"), name)
	}
	hop := filepath.Join(base, "hop")
	if err := os.Symlink(filepath.Join(base, "original"), hop); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink("hop", project); err != nil {
		t.Skip(err)
	}
	c := newArtifactCollector(project)
	c.pinHints()
	defer c.closeHints()
	output := filepath.Join(other, "out")
	got, err := c.openAbsoluteBuild(output)
	if err != nil {
		t.Fatalf("unchanged checkout through relative and absolute links: %v", err)
	}
	if !matchesRoot(got, output) {
		t.Error("did not open the distinct output directory")
	}
	got.Close()
	if err := os.Remove(hop); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"replacement", "checkout"} {
		if err := os.Symlink(target, hop); err != nil {
			t.Fatal(err)
		}
		dir, err := c.openAbsoluteBuild(output)
		if dir != nil {
			dir.Close()
		}
		if !os.IsPermission(err) {
			t.Errorf("accepted a distinct directory through %q: %v", target, err)
		}
		if err := os.Remove(hop); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRelativeBuildDoesNotFollowReplacedModule(t *testing.T) {
	parent := t.TempDir()
	project := filepath.Join(parent, "checkout")
	module := filepath.Join(project, "app")
	outside := t.TempDir()
	writeFile(t, filepath.Join(parent, "shared/libs/app.jar"), "original")
	if err := os.MkdirAll(module, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.FromSlash("../../shared"), filepath.Join(module, "out")); err != nil {
		t.Skip(err)
	}
	writeFile(t, filepath.Join(outside, "out/libs/app.jar"), "wrong")
	if err := os.Symlink("out", filepath.Join(module, "build")); err != nil {
		t.Skip(err)
	}
	c := newArtifactCollector(project)
	c.pinHints()
	defer c.closeHints()
	rel := filepath.Join("app", "build")
	parents, err := c.buildLinkParents(rel)
	if err != nil {
		t.Fatal(err)
	}
	defer parents.close()
	_, target, err := parents[len(parents)-1].lookup("build")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(module, module+"-old"); err != nil {
		t.Skip(err)
	}
	if next, err := c.readBuildLink(rel); !os.IsNotExist(err) {
		if next != nil {
			next.close()
		}
		t.Fatalf("expected missing module after rename, got %v", err)
	}
	if err := os.Symlink(outside, module); err != nil {
		t.Fatal(err)
	}
	link, err := c.resolveBuildLink(rel, target, parents)
	if err != nil {
		t.Fatal(err)
	}
	defer link.close()
	data, err := link.root.ReadFile(filepath.Join("libs", "app.jar"))
	if err != nil || string(data) != "original" {
		t.Fatalf("followed a replacement module: %q, %v", data, err)
	}
	if next, err := c.readBuildLink(rel); !os.IsPermission(err) {
		if next != nil {
			next.close()
		}
		t.Fatalf("accepted a symlink in the module path: %v", err)
	}
}
