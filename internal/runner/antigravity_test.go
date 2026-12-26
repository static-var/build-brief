//go:build !windows

package runner

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAntigravityLaunchMatchesClientVM(t *testing.T) {
	t.Setenv("GRADLE_USER_HOME", t.TempDir())
	t.Setenv("JAVA_OPTS", "-Xms256m")
	t.Setenv("GRADLE_OPTS", "-Dkeep=original")
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, "gradle.properties"), []byte("org.gradle.jvmargs=-Xmx3g -javaagent:project.jar -Dfoo=bar\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, launcher := range []string{"gradle", "gradlew"} {
		cmd := exec.Command(filepath.Join(project, launcher), "--console=plain", "test", "-Pnote=a|b")
		cmd.Dir = project
		cleanup, err := prepareSandboxGradle(cmd)
		if err != nil {
			t.Fatal(err)
		}
		if cleanup != nil {
			cleanup()
			t.Fatal("replaced explicit Gradle home")
		}
		opts := sandboxEnv(cmd, "GRADLE_OPTS")
		jvmArgs := strings.TrimPrefix(opts, "-Dkeep=original ")
		if !slices.Contains(cmd.Args, "-Dorg.gradle.daemon=false") ||
			!slices.Contains(cmd.Args, "-Dorg.gradle.jvmargs="+jvmArgs) ||
			slices.Contains(cmd.Args, "-Dorg.gradle.internal.instrumentation.agent=false") != (launcher == "gradlew") ||
			!slices.Equal(cmd.Args[len(cmd.Args)-3:], []string{"--console=plain", "test", "-Pnote=a|b"}) {
			t.Fatalf("%s launch args %q", launcher, cmd.Args)
		}
		if !strings.HasPrefix(opts, "-Dkeep=original -Xms256m -Xmx3g ") ||
			!strings.Contains(opts, "jdk.compiler/com.sun.tools.javac.util=") ||
			strings.Contains(opts, "project.jar") || os.Getenv("GRADLE_OPTS") != "-Dkeep=original" {
			t.Fatalf("unexpected Gradle options %q", opts)
		}
	}
}

func TestAntigravityIsolatesWrapperLocks(t *testing.T) {
	base := t.TempDir()
	t.Setenv("HOME", base)
	t.Setenv("GRADLE_USER_HOME", "")
	t.Setenv("GRADLE_RO_DEP_CACHE", "/explicit/ro-cache")
	t.Setenv("GRADLE_OPTS", "")
	t.Setenv("JAVA_OPTS", "")
	home := filepath.Join(base, ".gradle")
	rel := "wrapper/dists/gradle-9.9.3-bin/hash"
	for _, name := range []string{rel + "/gradle-9.9.3", "wrapper/dists/gradle-9.9.3-bin/unfinished/gradle-9.9.3", "caches/modules-2"} {
		if err := os.MkdirAll(filepath.Join(home, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, suffix := range []string{"ok", "lck"} {
		if err := os.WriteFile(filepath.Join(home, rel, "gradle-9.9.3-bin.zip."+suffix), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, "gradle.properties"), []byte("example=true"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("./gradlew", "help")
	cmd.Dir = base
	cleanup, err := prepareSandboxGradle(cmd)
	if err != nil {
		t.Fatal(err)
	}
	if cleanup == nil {
		t.Fatal("missing temporary Gradle home")
	}
	temp := sandboxEnv(cmd, "GRADLE_USER_HOME")
	if temp == "" || temp == home || sandboxEnv(cmd, "GRADLE_RO_DEP_CACHE") != "/explicit/ro-cache" ||
		!strings.Contains(sandboxEnv(cmd, "GRADLE_OPTS"), "-Xmx512m") {
		t.Fatalf("incorrect sandbox home or options for %q", temp)
	}
	for _, name := range []string{rel + "/gradle-9.9.3", rel + "/gradle-9.9.3-bin.zip.ok", "caches/modules-2", "gradle.properties"} {
		cached, err := os.Stat(filepath.Join(home, name))
		if err != nil {
			t.Fatal(err)
		}
		actual, err := os.Stat(filepath.Join(temp, name))
		if err != nil || !os.SameFile(cached, actual) {
			t.Fatalf("did not reuse %s: %v", name, err)
		}
	}
	for _, name := range []string{rel + "/gradle-9.9.3-bin.zip.lck", "wrapper/dists/gradle-9.9.3-bin/unfinished"} {
		if _, err := os.Lstat(filepath.Join(temp, name)); !os.IsNotExist(err) {
			t.Errorf("unexpected cache entry %s", name)
		}
	}
	cleanup()
	if _, err := os.Stat(temp); !os.IsNotExist(err) {
		t.Fatal("temporary home survived cleanup")
	}
	if _, err := os.Stat(filepath.Join(home, rel, "gradle-9.9.3")); err != nil {
		t.Fatal(err)
	}
}

func sandboxEnv(cmd *exec.Cmd, key string) string {
	for _, entry := range cmd.Environ() {
		if value, ok := strings.CutPrefix(entry, key+"="); ok {
			return value
		}
	}
	return ""
}
