package artifacts

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestLocalAliasVolume(t *testing.T) {
	for _, path := range []string{`\\host\share\`, `\\?\C:\`, `\\.\C:\`, `\??\C:\`, `1:\`, `C:`} {
		got := localAliasVolume(path, func(string) string {
			t.Fatalf("queried a drive for %q", path)
			return ""
		})
		if got != "" {
			t.Errorf("accepted %q as %q", path, got)
		}
	}
	for _, mapping := range []string{
		"", `\Device\Mup\host\share`, `\Device\LanmanRedirector\server\share`,
		`\??\UNC\host\share`, `\??\C:\dir`, `\Device\HarddiskVolume`, `\Device\HarddiskVolume2\dir`,
	} {
		if got := localAliasVolume(`Z:\`, func(string) string { return mapping }); got != "" {
			t.Errorf("accepted mapping %q as %q", mapping, got)
		}
	}
	got := localAliasVolume(`d:\`, func(drive string) string {
		if drive != "d:" {
			t.Fatalf("unexpected drive %q", drive)
		}
		return `\Device\HarddiskVolume12`
	})
	if got != `\\?\GLOBALROOT\Device\HarddiskVolume12\` {
		t.Fatalf("unexpected local volume %q", got)
	}
}

func localAliasTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	volume := filepath.VolumeName(dir) + `\`
	if localAliasVolume(volume, driveDevice) == "" {
		t.Skip("requires a temporary directory on a directly mapped local disk")
	}
	return dir
}

func TestAliasWalkOpensLocalDrive(t *testing.T) {
	project := localAliasTempDir(t)
	c := newArtifactCollector(project)
	root, err := os.OpenRoot(project)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	c.hintRoot = root
	from := buildParents{{root: root, rel: "."}}
	dir, err := c.walkBuildPath(project, from)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if !matchesRoot(dir, project) {
		t.Fatal("the intermediate drive did not reach the original directory")
	}
}

func TestAbsoluteBuildThroughJunction(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "checkout")
	if err := os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(base, "cache", "out")
	writeFile(t, filepath.Join(out, "libs", "app.jar"), "jar")
	cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", "alias", "cache")
	cmd.Dir = base
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("cannot create directory junction: %v (%s)", err, output)
	}

	c := newArtifactCollector(project)
	c.pinHints()
	defer c.closeHints()
	link, err := c.openBuildLink("build", filepath.Join(base, "alias", "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer link.close()
	if !matchesRoot(link.root, out) {
		t.Fatal("junction selected the wrong build directory")
	}
}
