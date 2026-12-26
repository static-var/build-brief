package hook

import (
	"os"
	"runtime"
	"testing"

	"build-brief/internal/rewrite"
)

func TestOpenCodeRewritesOnlyGradleLaunches(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	prefix := rewrite.ShellExecutable(binary)
	if runtime.GOOS == "windows" {
		prefix = rewrite.PowerShellExecutable(binary)
	}
	const launch = "./gradlew test -Pnote='a|b'"
	for command, want := range map[string]string{
		launch:                    prefix + " " + launch,
		"which gradle":            "",
		"command -v gradle":       "",
		"gradle test | tee out":   "",
		"build-brief gradle test": "",
		"echo gradle":             "",
	} {
		if code, out, err := run(OpenCode, command); code != 0 || out != want || err != "" {
			t.Errorf("hook %q = %d %q %q, want %q", command, code, out, err, want)
		}
	}
}
