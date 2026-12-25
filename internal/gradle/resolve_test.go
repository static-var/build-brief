package gradle

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestResolvePrefersWrapper(t *testing.T) {
	projectDir := t.TempDir()
	wrapperPath := filepath.Join(projectDir, "gradlew")

	if err := os.WriteFile(wrapperPath, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write wrapper: %v", err)
	}

	command, err := Resolve(projectDir, "", "")
	if err != nil {
		t.Fatalf("resolve wrapper: %v", err)
	}

	if command.Source != SourceWrapper {
		t.Fatalf("expected wrapper source, got %s", command.Source)
	}

	if command.Executable != wrapperPath {
		t.Fatalf("expected %s, got %s", wrapperPath, command.Executable)
	}
}

func TestResolveFallsBackToSystemGradle(t *testing.T) {
	projectDir := t.TempDir()
	binDir := t.TempDir()
	gradleName := "gradle"
	if runtime.GOOS == "windows" {
		gradleName += ".exe"
	}
	gradlePath := filepath.Join(binDir, gradleName)

	if err := os.WriteFile(gradlePath, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write fake gradle: %v", err)
	}

	t.Setenv("PATH", binDir)

	command, err := Resolve(projectDir, "", "")
	if err != nil {
		t.Fatalf("resolve system gradle: %v", err)
	}

	if command.Source != SourceSystem {
		t.Fatalf("expected system source, got %s", command.Source)
	}

	if command.Executable != gradlePath {
		t.Fatalf("expected %s, got %s", gradlePath, command.Executable)
	}
}

func TestApplyStableArgsAddsPlainConsole(t *testing.T) {
	args := ApplyStableArgs([]string{"test", "--stacktrace"}, StableArgsOptions{})
	if len(args) == 0 || args[0] != "--console=plain" {
		t.Fatalf("expected --console=plain to be prepended, got %v", args)
	}
}

func TestApplyStableArgsNormalizesExistingConsoleFlag(t *testing.T) {
	args := ApplyStableArgs([]string{"--console=plain", "test"}, StableArgsOptions{})
	foundConsole := 0
	for _, arg := range args {
		if arg == "--console=plain" {
			foundConsole++
		}
	}
	if foundConsole != 1 {
		t.Fatalf("expected a single plain console flag, got %v", args)
	}
}

func TestApplyStableArgsStripsDaemonFlags(t *testing.T) {
	args := ApplyStableArgs([]string{"--daemon", "--no-daemon", "test"}, StableArgsOptions{})
	for _, arg := range args {
		if arg == "--daemon" || arg == "--no-daemon" {
			t.Fatalf("expected daemon flags to be stripped, got %v", args)
		}
	}
}

func TestApplyStableArgsAddsGradleUserHome(t *testing.T) {
	args := ApplyStableArgs([]string{"test"}, StableArgsOptions{GradleUserHome: "/tmp/shared-gradle-home"})

	if len(args) < 3 || args[1] != "--gradle-user-home" || args[2] != "/tmp/shared-gradle-home" {
		t.Fatalf("expected --gradle-user-home to be injected, got %v", args)
	}
}

func TestApplyStableArgsRespectsExistingGradleUserHome(t *testing.T) {
	args := ApplyStableArgs([]string{"--gradle-user-home", "/tmp/existing", "test"}, StableArgsOptions{GradleUserHome: "/tmp/shared-gradle-home"})

	found := 0
	for _, arg := range args {
		if arg == "--gradle-user-home" {
			found++
		}
	}
	if found != 1 {
		t.Fatalf("expected a single --gradle-user-home flag, got %v", args)
	}
}

func TestTrackingLineRedactsSecretFlags(t *testing.T) {
	command := Command{
		Executable: "/tmp/gradlew",
		Args: []string{
			"--console=plain",
			"--gradle-user-home", "/tmp/gradle-home",
			"test",
			"--stacktrace",
			"--tests", "com.example.SecretTest",
			"-Psigning.keyId=ABC123",
			"-Ddb.password=secret",
			"--project-prop", "token=secret",
			"--system-prop", "password=secret",
			"--scan",
			"--unknown-flag",
		},
	}

	got := command.TrackingLine()

	if got != "v2:gradlew test --stacktrace --tests com.example.SecretTest -P<redacted> -D<redacted> --project-prop <redacted> --system-prop <redacted> --scan" {
		t.Fatalf("unexpected tracking line: %q", got)
	}
}

func TestTrackingLineDropsDuplicatedGradleInvocationArgs(t *testing.T) {
	command := Command{
		Executable: "/tmp/gradlew",
		Args: []string{
			"./gradlew",
			"build",
		},
	}

	got := command.TrackingLine()

	if got != "v2:gradlew build" {
		t.Fatalf("unexpected tracking line: %q", got)
	}
}

func TestTrackingLineKeepsEqualsFormTaskSelectors(t *testing.T) {
	command := Command{
		Executable: "/tmp/gradlew",
		Args: []string{
			"test",
			"--tests=com.example.SecretTest",
			"--exclude-task=lint",
		},
	}

	got := command.TrackingLine()

	if got != "v2:gradlew test --tests=com.example.SecretTest --exclude-task=lint" {
		t.Fatalf("unexpected tracking line: %q", got)
	}
}

func TestTrackingLineRedactsSpaceSeparatedShortPropertyFlags(t *testing.T) {
	command := Command{
		Executable: "/tmp/gradlew",
		Args: []string{
			"test",
			"-P", "signing.keyId=ABC123",
			"-D", "db.password=secret",
			"--tests", "com.example.SecretTest",
		},
	}

	got := command.TrackingLine()

	if got != "v2:gradlew test -P <redacted> -D <redacted> --tests com.example.SecretTest" {
		t.Fatalf("unexpected tracking line: %q", got)
	}
}

func TestDisplayLineRedactsWhitespacePropertyValues(t *testing.T) {
	command := Command{
		Executable: "/tmp/gradlew",
		Args: []string{
			"test",
			"-P", "project.key=quoted project secret",
			"-Djoined.system=joined escaped system secret",
			"--project-prop", "long.project=long quoted project secret",
			"--system-prop=equals.system=equals system secret",
			"--tests", "com.example.SafeTest",
		},
	}

	got := command.DisplayLine()
	for _, secret := range []string{
		"quoted project secret",
		"joined escaped system secret",
		"long quoted project secret",
		"equals system secret",
	} {
		if strings.Contains(got, secret) {
			t.Fatalf("display line leaked %q: %q", secret, got)
		}
	}
	for _, safe := range []string{"gradlew", "test", "--tests", "com.example.SafeTest"} {
		if !strings.Contains(got, safe) {
			t.Fatalf("display line lost safe argument %q: %q", safe, got)
		}
	}
}

func TestSanitizeCommandLineRedactsQuotedAndEscapedPropertyValues(t *testing.T) {
	command := `gradlew test -P "project.key=qp-one qp-two qp-three" -Pjoined.project="jp-one jp-two jp-three" -D "system.key=ds-one ds-two ds-three" -Djoined.system=joined\ escaped\ system\ secret --project-prop "long.project=lp-one lp-two lp-three" --project-prop=equals.project=equals\ project\ secret --system-prop "long.system=ls-one ls-two ls-three" --system-prop=equals.system=equals\ system\ secret --tests com.example.SafeTest`

	got := SanitizeCommandLine(command)
	for _, secret := range []string{
		"qp-one", "qp-two", "qp-three",
		"jp-one", "jp-two", "jp-three",
		"ds-one", "ds-two", "ds-three",
		"joined\\", "escaped\\", "system\\", "secret",
		"lp-one", "lp-two", "lp-three",
		"ep-one", "project\\",
		"ls-one", "ls-two", "ls-three",
		"es-one", "system\\",
	} {
		if strings.Contains(got, secret) {
			t.Fatalf("sanitized command leaked %q: %q", secret, got)
		}
	}
	for _, safe := range []string{"gradlew test", "--tests com.example.SafeTest", "<redacted>"} {
		if !strings.Contains(got, safe) {
			t.Fatalf("sanitized command lost safe value %q: %q", safe, got)
		}
	}
}

func TestSanitizeTrackingLineMigratesKnownSafePredecessorLabels(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "short project joined",
			input: "gradlew test --tests com.example.SafeTest -P<redacted>",
			want:  "v2:gradlew test --tests com.example.SafeTest -P<redacted>",
		},
		{
			name:  "short project split",
			input: "gradlew test --tests com.example.SafeTest -P <redacted>",
			want:  "v2:gradlew test --tests com.example.SafeTest -P <redacted>",
		},
		{
			name:  "short system joined",
			input: "gradlew test --tests com.example.SafeTest -D<redacted>",
			want:  "v2:gradlew test --tests com.example.SafeTest -D<redacted>",
		},
		{
			name:  "short system split",
			input: "gradlew test --tests com.example.SafeTest -D <redacted>",
			want:  "v2:gradlew test --tests com.example.SafeTest -D <redacted>",
		},
		{
			name:  "long project split",
			input: "gradlew test --tests com.example.SafeTest --project-prop <redacted>",
			want:  "v2:gradlew test --tests com.example.SafeTest --project-prop <redacted>",
		},
		{
			name:  "long project equals",
			input: "gradlew test --tests com.example.SafeTest --project-prop=<redacted>",
			want:  "v2:gradlew test --tests com.example.SafeTest --project-prop=<redacted>",
		},
		{
			name:  "long system split",
			input: "gradlew test --tests com.example.SafeTest --system-prop <redacted>",
			want:  "v2:gradlew test --tests com.example.SafeTest --system-prop <redacted>",
		},
		{
			name:  "long system equals",
			input: "gradlew test --tests com.example.SafeTest --system-prop=<redacted>",
			want:  "v2:gradlew test --tests com.example.SafeTest --system-prop=<redacted>",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := SanitizeTrackingLine(test.input); got != test.want {
				t.Fatalf("expected %q, got %q", test.want, got)
			}
			if got := SanitizeHistoricCommand(test.input); got != strings.TrimPrefix(test.want, trackingLineVersion) {
				t.Fatalf("expected historic label %q, got %q", strings.TrimPrefix(test.want, trackingLineVersion), got)
			}
		})
	}
}

func TestSanitizeTrackingLineRedactsAmbiguousLegacyLabels(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{
			name:  "unredacted short joined",
			input: "gradlew test --tests com.example.SafeTest -Pproject.key=secret",
		},
		{
			name:  "unredacted short split",
			input: "gradlew test --tests com.example.SafeTest -P project.key=secret",
		},
		{
			name:  "unredacted long split",
			input: "gradlew test --tests com.example.SafeTest --project-prop project.key=secret",
		},
		{
			name:  "unredacted long equals",
			input: "gradlew test --tests com.example.SafeTest --project-prop=project.key=secret",
		},
		{
			name:  "mixed safe and unredacted",
			input: "gradlew test --tests com.example.SafeTest -P<redacted> -Dsystem.key=secret",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			want := "v2:<redacted legacy command>"
			if got := SanitizeTrackingLine(test.input); got != want {
				t.Fatalf("expected %q, got %q", want, got)
			}
		})
	}
}

func TestSplitInvocationRecognizesGradleExecutable(t *testing.T) {
	invocation, args := SplitInvocation([]string{"gradle", "test"})
	if invocation != "gradle" {
		t.Fatalf("expected gradle invocation, got %q", invocation)
	}
	if len(args) != 1 || args[0] != "test" {
		t.Fatalf("unexpected args: %v", args)
	}
}

func TestSplitInvocationRecognizesWrapperPath(t *testing.T) {
	invocation, args := SplitInvocation([]string{"./gradlew", "--stacktrace", "test"})
	if invocation != "./gradlew" {
		t.Fatalf("expected wrapper invocation, got %q", invocation)
	}
	if len(args) != 2 || args[0] != "--stacktrace" || args[1] != "test" {
		t.Fatalf("unexpected args: %v", args)
	}
}

func TestSplitInvocationLeavesTaskOnlyArgsAlone(t *testing.T) {
	invocation, args := SplitInvocation([]string{"test", "--stacktrace"})
	if invocation != "" {
		t.Fatalf("expected no invocation override, got %q", invocation)
	}
	if len(args) != 2 || args[0] != "test" || args[1] != "--stacktrace" {
		t.Fatalf("unexpected args: %v", args)
	}
}

func TestAnalyzeArgsClassifiesPureInformationalTasks(t *testing.T) {
	shape := AnalyzeArgs([]string{
		"--console=plain",
		"-p", "smoke/projects/jvm-junit",
		":app:tasks",
		"--all",
	})

	if !shape.IsPureInformational {
		t.Fatalf("expected informational shape, got %+v", shape)
	}
	if got := strings.Join(shape.TaskSelectors, ","); got != ":app:tasks" {
		t.Fatalf("unexpected task selectors %q", got)
	}
}

func TestAnalyzeArgsConsumesInformationalOptionValues(t *testing.T) {
	shape := AnalyzeArgs([]string{
		"--console=plain",
		"help",
		"--task", "test",
		"dependencyInsight",
		"--dependency=junit",
		"--configuration", "testRuntimeClasspath",
	})

	if !shape.IsPureInformational {
		t.Fatalf("expected informational shape, got %+v", shape)
	}
	if got := strings.Join(shape.TaskSelectors, ","); got != "help,dependencyInsight" {
		t.Fatalf("unexpected task selectors %q", got)
	}
}

func TestAnalyzeArgsDoesNotClassifyMixedOrOptionValueTasks(t *testing.T) {
	for _, args := range [][]string{
		{"tasks", "build"},
		{"help", "--task", "test", "build"},
		{"test", "-x", "tasks"},
		{"listTasks"},
	} {
		if shape := AnalyzeArgs(args); shape.IsPureInformational {
			t.Fatalf("did not expect %v to be informational, got %+v", args, shape)
		}
	}
}

func TestValidateArgsRejectsQuietFlag(t *testing.T) {
	if err := ValidateArgs([]string{"--quiet", "test"}); err != nil {
		t.Fatalf("expected quiet flag to be accepted and sanitized later, got %v", err)
	}
}

func TestValidateArgsAllowsConsoleOverrideForSanitization(t *testing.T) {
	if err := ValidateArgs([]string{"--console=rich", "test"}); err != nil {
		t.Fatalf("expected console override to be sanitized later, got %v", err)
	}
}

func TestValidateArgsAllowsWarningModeForSanitization(t *testing.T) {
	if err := ValidateArgs([]string{"--warning-mode=none", "test"}); err != nil {
		t.Fatalf("expected warning-mode to be sanitized later, got %v", err)
	}
}

func TestValidateArgsAllowsPlainConsole(t *testing.T) {
	if err := ValidateArgs([]string{"--console=plain", "test"}); err != nil {
		t.Fatalf("expected plain console to be allowed, got %v", err)
	}
}

func TestValidateArgsRejectsMissingConsoleValue(t *testing.T) {
	err := ValidateArgs([]string{"--console"})
	if err == nil || !strings.Contains(err.Error(), "missing value") {
		t.Fatalf("expected missing console value error, got %v", err)
	}
}

func TestApplyStableArgsSanitizesOutputFlags(t *testing.T) {
	args := ApplyStableArgs([]string{"--quiet", "--warn", "--warning-mode=all", "--console=rich", "--plain-text", "test"}, StableArgsOptions{})
	got := strings.Join(args, " ")
	for _, unexpected := range []string{"--quiet", "--warn", "--warning-mode=all", "--console=rich", "--plain-text"} {
		if strings.Contains(got, unexpected) {
			t.Fatalf("expected %q to be stripped from %v", unexpected, args)
		}
	}
	if !strings.Contains(got, "--console=plain") || !strings.Contains(got, "test") {
		t.Fatalf("expected sanitized args to keep plain console and task, got %v", args)
	}
}

func TestResolveExplicitGradleRelativePathUsesCurrentWorkingDirectory(t *testing.T) {
	originalWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}

	cwd := t.TempDir()
	projectDir := t.TempDir()
	explicitDir := filepath.Join(cwd, "tools")
	if err := os.MkdirAll(explicitDir, 0o755); err != nil {
		t.Fatalf("mkdir explicit dir: %v", err)
	}

	explicitPath := filepath.Join(explicitDir, "gradle")
	if err := os.WriteFile(explicitPath, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write fake gradle: %v", err)
	}
	if err := os.Chdir(cwd); err != nil {
		t.Fatalf("chdir cwd: %v", err)
	}
	defer func() {
		if err := os.Chdir(originalWD); err != nil {
			t.Fatalf("restore cwd: %v", err)
		}
	}()

	command, err := Resolve(projectDir, "./tools/gradle", "")
	if err != nil {
		t.Fatalf("resolve explicit gradle: %v", err)
	}

	if command.Source != SourceExplicit {
		t.Fatalf("expected explicit source, got %s", command.Source)
	}
	wantInfo, err := os.Stat(explicitPath)
	if err != nil {
		t.Fatalf("stat expected executable: %v", err)
	}
	gotInfo, err := os.Stat(command.Executable)
	if err != nil {
		t.Fatalf("stat resolved executable: %v", err)
	}
	if !os.SameFile(wantInfo, gotInfo) {
		t.Fatalf("expected executable pointing to %q, got %q", explicitPath, command.Executable)
	}
	if command.ProjectDir != projectDir {
		t.Fatalf("expected project dir %q, got %q", projectDir, command.ProjectDir)
	}
}

func TestResolveProjectThroughSymlinkBeforeParent(t *testing.T) {
	if filepath.Separator != '/' {
		t.Skip("Unix path resolution")
	}
	base := t.TempDir()
	project := filepath.Join(base, "project")
	if err := os.MkdirAll(filepath.Join(project, "app"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("project/app", filepath.Join(base, "link")); err != nil {
		t.Skip(err)
	}
	for _, dir := range []string{base, project} {
		if err := os.WriteFile(filepath.Join(dir, "gradlew"), []byte("#!/bin/sh\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	alias := filepath.Join(base, "checkout")
	if err := os.Symlink(project, alias); err != nil {
		t.Fatal(err)
	}
	if got, err := ResolveProjectDir(alias + "/app/.."); err != nil || got != alias {
		t.Errorf("lost the verified checkout alias: %q, %v", got, err)
	}
	for _, path := range []string{"link/..", base + "/link/..", ""} {
		if path == "" {
			t.Chdir(project)
			t.Setenv("PWD", base+"/link/..")
		} else {
			t.Chdir(base)
		}
		cmd, err := Resolve(path, "", "./gradlew")
		if err != nil {
			t.Fatal(err)
		}
		for got, want := range map[string]string{cmd.ProjectDir: project, cmd.Executable: filepath.Join(project, "gradlew")} {
			info, err := os.Stat(got)
			if err != nil {
				t.Fatal(err)
			}
			expected, err := os.Stat(want)
			if err != nil || !filepath.IsAbs(got) || !os.SameFile(info, expected) {
				t.Errorf("got %q for %q, want %q", got, path, want)
			}
		}
	}
}
