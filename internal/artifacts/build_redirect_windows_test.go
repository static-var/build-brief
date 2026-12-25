package artifacts

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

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
	defer link.root.Close()
	if !matchesRoot(link.root, out) {
		t.Fatal("junction selected the wrong build directory")
	}
}
