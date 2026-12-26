package runner

import (
	"bufio"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Disabling the daemon alone still forks a single-use daemon when the
// launcher's heap or instrumentation agent differs from the requested JVM.
func prepareSandboxGradle(cmd *exec.Cmd) (func(), error) {
	launcher := filepath.Base(cmd.Path)
	if launcher != "gradle" && launcher != "gradlew" {
		return nil, nil
	}
	jvmArgs := sandboxJVMArgs(cmd.Dir)
	opts := os.Getenv("GRADLE_OPTS")
	if opts != "" {
		opts += " "
	}
	cmd.Env = append(cmd.Environ(), "GRADLE_OPTS="+opts+jvmArgs)
	flags := []string{"-Dorg.gradle.daemon=false", "-Dorg.gradle.jvmargs=" + jvmArgs}
	if launcher == "gradlew" {
		flags = append(flags, "-Dorg.gradle.internal.instrumentation.agent=false")
	}
	cmd.Args = slices.Insert(cmd.Args, 1, flags...)

	if os.Getenv("GRADLE_USER_HOME") != "" {
		return nil, nil
	}
	for _, arg := range cmd.Args[1:] {
		if arg == "--gradle-user-home" || strings.HasPrefix(arg, "--gradle-user-home=") ||
			strings.HasPrefix(arg, "-g") || strings.HasPrefix(arg, "-Dgradle.user.home=") {
			return nil, nil
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	source := filepath.Join(home, ".gradle")
	temp, err := os.MkdirTemp("", "build-brief-gradle-")
	if err != nil {
		return nil, err
	}
	cleanup := func() { os.RemoveAll(temp) }
	if err := linkGradleCache(source, temp, launcher == "gradlew"); err != nil {
		cleanup()
		return nil, err
	}
	cmd.Env = append(cmd.Env, "GRADLE_USER_HOME="+temp)
	return cleanup, nil
}

// Gradle checks the launcher options before reusing the JVM. The compiler
// exports also let Gradle run javac without a separate worker connection.
func sandboxJVMArgs(dir string) string {
	const compiler = "--add-exports=jdk.compiler/com.sun.tools.javac.api=ALL-UNNAMED --add-exports=jdk.compiler/com.sun.tools.javac.util=ALL-UNNAMED"
	minHeap, maxHeap := "-Xms64m", "-Xmx512m"
	valid := regexp.MustCompile(`^-Xm[sx][1-9][0-9]*[kKmMgG]?$`)
	// Never inject arbitrary project options into the launcher.
	for _, opts := range []string{projectJVMArgs(dir), os.Getenv("JAVA_OPTS"), os.Getenv("GRADLE_OPTS")} {
		for _, arg := range strings.Fields(opts) {
			if !valid.MatchString(arg) {
				continue
			}
			if strings.HasPrefix(arg, "-Xms") {
				minHeap = arg
			} else {
				maxHeap = arg
			}
		}
	}
	return minHeap + " " + maxHeap + " " + compiler
}

func projectJVMArgs(dir string) string {
	path := filepath.Join(dir, "gradle.properties")
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	var args string
	scanner := bufio.NewScanner(io.LimitReader(f, 64<<10))
	for scanner.Scan() {
		key, value, ok := strings.Cut(scanner.Text(), "=")
		if ok && strings.TrimSpace(key) == "org.gradle.jvmargs" {
			args = value
		}
	}
	return args
}

func linkGradleCache(source, temp string, wrapper bool) error {
	// Share only the dependency cache with its own lock. The global journal
	// can be held by a daemon the sandbox cannot contact.
	modules := filepath.Join(source, "caches", "modules-2")
	if info, err := os.Lstat(modules); err == nil && info.IsDir() {
		if err := os.Mkdir(filepath.Join(temp, "caches"), 0700); err != nil {
			return err
		}
		if err := os.Symlink(modules, filepath.Join(temp, "caches", "modules-2")); err != nil {
			return err
		}
	}
	properties := filepath.Join(source, "gradle.properties")
	if info, err := os.Lstat(properties); err == nil && info.Mode().IsRegular() {
		if f, err := os.Open(properties); err == nil {
			f.Close()
			if err := os.Symlink(properties, filepath.Join(temp, "gradle.properties")); err != nil {
				return err
			}
		}
	}
	if wrapper {
		return linkCachedWrappers(source, temp)
	}
	return nil
}

// Keep the URL hash used by the wrapper, but give it a private writable
// directory for its lock. Only link installations marked complete by Gradle.
func linkCachedWrappers(source, temp string) error {
	markers, err := fs.Glob(os.DirFS(source), "wrapper/dists/gradle-*/*/*.zip.ok")
	if err != nil {
		return err
	}
	for _, marker := range markers {
		dir := filepath.Dir(marker)
		name := filepath.Base(filepath.Dir(dir))
		if filepath.Base(marker) != name+".zip.ok" {
			continue
		}
		dist := strings.TrimSuffix(strings.TrimSuffix(name, "-bin"), "-all")
		if dist == name {
			continue
		}
		install := filepath.Join(dir, dist)
		if info, err := os.Lstat(filepath.Join(source, install)); err != nil || !info.IsDir() {
			continue
		}
		if info, err := os.Lstat(filepath.Join(source, marker)); err != nil || !info.Mode().IsRegular() {
			continue
		}
		if err := os.MkdirAll(filepath.Join(temp, dir), 0700); err != nil {
			return err
		}
		for _, rel := range []string{install, marker} {
			if err := os.Symlink(filepath.Join(source, rel), filepath.Join(temp, rel)); err != nil {
				return err
			}
		}
	}
	return nil
}
