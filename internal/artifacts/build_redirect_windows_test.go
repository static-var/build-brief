package artifacts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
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
	return localAliasDir(t, t.TempDir())
}

func localAliasDir(t *testing.T, path string) string {
	t.Helper()
	dir, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()

	// Normalizing an SMB path can require access to every parent directory.
	const fileNameOpened = 0x8
	localFixturePath(t, dir, fileNameOpened)
	return localFixturePath(t, dir, 0)
}

func localFixturePath(t *testing.T, dir *os.File, flags uint32) string {
	t.Helper()
	buf := make([]uint16, windows.MAX_PATH)
	for {
		n, err := windows.GetFinalPathNameByHandle(windows.Handle(dir.Fd()), &buf[0], uint32(len(buf)), flags)
		if err == windows.ERROR_PATH_NOT_FOUND {
			t.Skip("temporary directory has no DOS drive mapping")
		}
		if err != nil {
			t.Fatal(err)
		}
		if n >= uint32(len(buf)) {
			buf = make([]uint16, n+1)
			continue
		}
		resolved := strings.TrimPrefix(windows.UTF16ToString(buf[:n]), `\\?\`)
		if len(resolved) < 3 || localAliasVolume(resolved[:3], driveDevice) == "" {
			t.Skip("requires a temporary directory on a directly mapped local disk")
		}
		return resolved
	}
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
	dir, err := c.walkBuildPath(project, from, true)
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
	via := filepath.Join(base, "alias", "out")
	link, err := c.openBuildLink("build", via)
	if err != nil {
		t.Fatal(err)
	}
	defer link.close()
	if !matchesRoot(link.root, out) {
		t.Fatal("junction selected the wrong build directory")
	}
	t.Run("fixture path", func(t *testing.T) {
		if got, want := localAliasDir(t, via), localAliasDir(t, out); got != want {
			t.Fatalf("fixture path through junction = %q, want %q", got, want)
		}
	})
}

func TestRelativeBuildWithForwardSlashes(t *testing.T) {
	base := localAliasTempDir(t)
	project := filepath.Join(base, "checkout")
	if err := os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(base, "shared")
	writeFile(t, filepath.Join(output, "libs", "app.jar"), "original")
	c := newArtifactCollector(project)
	c.pinHints()
	defer c.closeHints()
	link, err := c.openBuildLink("build", "../shared")
	if err != nil {
		t.Fatal(err)
	}
	defer link.close()
	if !matchesRoot(link.root, output) {
		t.Fatal("relative build did not reach the sibling directory")
	}
}
