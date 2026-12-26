package rewrite

import (
	"os/exec"
	"runtime"
	"testing"
)

func requireUnixShellContext(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Windows chains and environment-prefixed commands are left unchanged")
	}
}

func TestShellCommandWithExecutablePreservesArguments(t *testing.T) {
	requireUnixShellContext(t)
	const binary = `/tools & $HOME 'quoted'/build-brief`
	for _, tc := range []struct{ input, want string }{
		{`PATH=/empty ./gradlew test -Pnote=build-brief`, `PATH=/empty "/tools & \$HOME 'quoted'/build-brief" ./gradlew test -Pnote=build-brief`},
		{`which gradle && gradle test`, `command -v "/tools & \$HOME 'quoted'/build-brief" && "/tools & \$HOME 'quoted'/build-brief" gradle test`},
		{`build-brief test && gradle check`, `build-brief test && "/tools & \$HOME 'quoted'/build-brief" gradle check`},
	} {
		got, changed := ShellCommandWithExecutable(tc.input, binary)
		if !changed || got != tc.want {
			t.Fatalf("rewrite %q = %q, %t; want %q", tc.input, got, changed, tc.want)
		}
	}
}

func TestPowerShellCommandWithExecutable(t *testing.T) {
	const binary = `C:\tools & $HOME 'quoted'\build-brief.exe`
	for _, tc := range []struct{ input, want string }{
		{`./gradlew test -Pnote=build-brief`, `& 'C:\tools & $HOME ''quoted''\build-brief.exe' ./gradlew test -Pnote=build-brief`},
		{`.\gradlew test`, `& 'C:\tools & $HOME ''quoted''\build-brief.exe' .\gradlew test`},
		{`.\GradleW test`, `& 'C:\tools & $HOME ''quoted''\build-brief.exe' .\GradleW test`},
		{"gradle --include-build a`;b test", "& 'C:\\tools & $HOME ''quoted''\\build-brief.exe' gradle --include-build a`;b test"},
		{`which gradle`, `Get-Command -Name 'C:\tools & $HOME ''quoted''\build-brief.exe'`},
		{`Get-Command -Name gradle`, `Get-Command -Name 'C:\tools & $HOME ''quoted''\build-brief.exe'`},
		{`gradle --% test -Pnote=a;gradle check`, `& 'C:\tools & $HOME ''quoted''\build-brief.exe' gradle --% test -Pnote=a;gradle check`},
	} {
		got, changed := PowerShellCommandWithExecutable(tc.input, binary)
		if !changed || got != tc.want {
			t.Fatalf("rewrite %q = %q, %t; want %q", tc.input, got, changed, tc.want)
		}
	}
	if got, changed := ShellCommand(`.\gradlew.bat test`); changed || got != `.\gradlew.bat test` {
		t.Fatalf("PowerShell matching leaked into Bash: %q, %t", got, changed)
	}
}

func TestLiteralPipesInGradleArguments(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, command := range []string{`gradle test -Pnote='a|b'`, `./gradlew test "-Pnote=a||b"`, `gradle test -Pnote=a\|b`} {
		if got, changed := ShellCommand(command); !changed || got != "build-brief "+command {
			t.Errorf("Bash rewrite %q = %q, %t", command, got, changed)
		}
	}
	const ps = "gradle test -Pnote=a`|b '-Pother=c|d'  "
	if got, changed := PowerShellCommandWithExecutable(ps, "bb"); !changed || got != "& 'bb' "+ps {
		t.Errorf("PowerShell rewrite %q = %q, %t", ps, got, changed)
	}
}

func TestShellPipelinesStayUnchanged(t *testing.T) {
	for _, command := range []string{`gradle test -Pnote='a|b'|tee log`, `gradle test |& cat`, `gradle test -Pnote=a\\|cat`, `gradle test -Pnote='a|b`} {
		for _, render := range []func(string, string) (string, bool){ShellCommandWithExecutable, PowerShellCommandWithExecutable} {
			if got, changed := render(command, "bb"); changed || got != command {
				t.Errorf("changed %q to %q", command, got)
			}
		}
	}
	for _, ps := range []string{`gradle --% test | Out-String`, `gradle test “it's” | Select-String “that's”`} {
		if got, changed := PowerShellCommandWithExecutable(ps, "bb"); changed || got != ps {
			t.Errorf("changed %q to %q", ps, got)
		}
	}
}

func TestMultilineCommandsStayUnchanged(t *testing.T) {
	for _, command := range []string{"gradle\nWrite-Output done", " .\\gradlew.bat\nWrite-Output done"} {
		for _, render := range []func(string, string) (string, bool){ShellCommandWithExecutable, PowerShellCommandWithExecutable} {
			if got, changed := render(command, "/tools/build-brief"); changed || got != command {
				t.Fatalf("changed a multiline script: %q, %t", got, changed)
			}
		}
	}
}

func TestCompoundCommandsStayUnchanged(t *testing.T) {
	for _, command := range []string{`gradle test "-Pnote=$(Write-Output ";gradle test;x")"`, "gradle test `echo x`", `echo ${name:-";gradle test"}`, `echo done; <# comment; .\gradlew test; #>`, `(gradle test)`, `& { gradle test }`, `[[ ready == ready && gradle == gradle ]]`, `printf '%s\n' $'it\'s; gradle test; done'`, `case x in x) echo ready; gradle test;; esac`, `printf '%s\n' $[1 && gradle == gradle]`} {
		if got, changed := ShellCommand(command); changed || got != command {
			t.Fatalf("changed compound Bash syntax: %q, %t", got, changed)
		}
		for _, render := range []func(string, string) (string, bool){ShellCommandWithExecutable, PowerShellCommandWithExecutable} {
			// Backticks delimit Bash substitutions and escape PowerShell characters.
			if command == "gradle test `echo x`" {
				continue
			}
			if got, changed := render(command, "/tools/build-brief"); changed || got != command {
				t.Fatalf("changed compound syntax: %q, %t", got, changed)
			}
		}
	}
}

func TestPowerShellStopParsingToken(t *testing.T) {
	for _, tc := range []struct {
		command string
		want    bool
	}{
		{`/bin/echo --% literal; gradle test`, true},
		{`gradle test '--%'`, false},
		{`gradle test "--%"`, false},
		{"gradle test --`%", false},
		{`echo done # --% literal`, false},
		{`echo done <# --% #>`, false},
	} {
		if got := HasPowerShellStopParsing(tc.command); got != tc.want {
			t.Fatalf("stop-parsing detection for %q = %t, want %t", tc.command, got, tc.want)
		}
	}
}

func TestBatchExceptionOnlyAppliesToExecutable(t *testing.T) {
	requireUnixShellContext(t)
	for _, command := range []string{`./gradlew.bat test`, `.\GradleW.BAT test`, `command -v ./gradlew.bat && ./gradlew.bat test`, `Get-Command .\GradleW.BAT`} {
		for _, render := range []func(string, string) (string, bool){ShellCommandWithExecutable, PowerShellCommandWithExecutable} {
			if got, changed := render(command, "/tools/build-brief"); changed || got != command {
				t.Fatalf("rewrote a batch executable: %q, %t", got, changed)
			}
		}
	}
	for _, command := range []string{`gradle test -Pfile=script.bat`, `gradle test # script.cmd`, `echo script.bat; gradle test`, `./gradlew.bat test; gradle check`} {
		if got, changed := ShellCommand(command); !changed {
			t.Fatalf("ignored Gradle because another token mentions a batch script: %q", got)
		}
	}
}

func TestBashTrailingEscapesPreserveArguments(t *testing.T) {
	requireUnixShellContext(t)
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash unavailable")
	}
	for _, command := range []string{"gradle test value\\ \n", "gradle test value\\\\\n", "gradle test value\\ ; gradle check\n"} {
		rewritten, changed := ShellCommand(command)
		if !changed {
			t.Fatalf("did not rewrite terminated Bash command: %q", command)
		}
		run := func(script string) string {
			t.Helper()
			output, err := exec.Command(bash, "-c", "gradle() { printf '<%s>\\n' \"$@\"; }; build-brief() { \"$@\"; }; "+script).CombinedOutput()
			if err != nil {
				t.Fatalf("execute Bash fixture: %v: %s", err, output)
			}
			return string(output)
		}
		if before, after := run(command), run(rewritten); before != after {
			t.Fatalf("changed Bash arguments: before=%q after=%q command=%q", before, after, rewritten)
		}
	}
}

func TestOuterLineTerminatorsDoNotDisableRewriting(t *testing.T) {
	for _, command := range []string{"./gradlew test\n", "./gradlew test\r\n", "\r\n./gradlew test\r\n", " \t\r\n ./gradlew test\r\n \t"} {
		if got, changed := ShellCommand(command); !changed || got != "build-brief ./gradlew test" {
			t.Fatalf("did not rewrite a terminated command: %q, %t", got, changed)
		}
		if got, changed := ShellCommandWithExecutable(command, "/tools/build-brief"); !changed || got != `"/tools/build-brief" ./gradlew test` {
			t.Fatalf("did not rewrite a terminated Bash command: %q, %t", got, changed)
		}
		if got, changed := PowerShellCommandWithExecutable(command, "/tools/build-brief"); !changed || got != `& '/tools/build-brief' ./gradlew test` {
			t.Fatalf("did not rewrite a terminated PowerShell command: %q, %t", got, changed)
		}
	}
	const unrelated = "\necho hello\r\n"
	if got, changed := ShellCommand(unrelated); changed || got != unrelated {
		t.Fatalf("changed an unrelated terminated command: %q, %t", got, changed)
	}
}

func TestShellCommentsAreNotCommands(t *testing.T) {
	requireUnixShellContext(t)
	for _, command := range []string{`echo done # then run; .\gradlew.bat test`, `# gradle test; gradle check`} {
		for _, render := range []func(string, string) (string, bool){ShellCommandWithExecutable, PowerShellCommandWithExecutable} {
			if got, changed := render(command, "/tools/build-brief"); changed || got != command {
				t.Fatalf("rewrote a shell comment: %q, %t", got, changed)
			}
		}
	}
	if got, changed := ShellCommand(`echo hello\ #literal; gradle test`); !changed || got != `echo hello\ #literal ; build-brief gradle test` {
		t.Fatalf("mistook an escaped space for a Bash token boundary: %q, %t", got, changed)
	}
	const input = "Write-Output hello` #literal; gradle test"
	const want = "Write-Output hello` #literal; & '/tools/build-brief' gradle test"
	if got, changed := PowerShellCommandWithExecutable(input, "/tools/build-brief"); !changed || got != want {
		t.Fatalf("mistook an escaped space for a PowerShell token boundary: %q, %t", got, changed)
	}
}

func TestShellCommandPreservesArgumentMeaning(t *testing.T) {
	requireUnixShellContext(t)
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash unavailable")
	}
	command := `printf '%s\n' 'a\'; printf '%s\n' 'x;gradle test;y' && JAVA_OPTS='a\' gradle check`
	rewritten, changed := ShellCommand(command)
	if !changed {
		t.Fatal("expected Gradle invocation to be rewritten")
	}
	functions := "gradle() { printf '%s\\n' \"$JAVA_OPTS\" \"$@\"; }; build-brief() { \"$@\"; }; "
	run := func(script string) string {
		t.Helper()
		output, err := exec.Command(bash, "-c", functions+script).CombinedOutput()
		if err != nil {
			t.Fatalf("execute shell fixture: %v: %s", err, output)
		}
		return string(output)
	}
	if before, after := run(command), run(rewritten); before != after {
		t.Fatalf("rewrite changed argument meaning: before=%q after=%q", before, after)
	}
}

func TestShellCommandPreservesSingleQuotedBackslashes(t *testing.T) {
	requireUnixShellContext(t)
	for _, tc := range []struct{ input, want string }{
		{`echo 'a\'; echo 'x;gradle test;y' && gradle check`, `echo 'a\' ; echo 'x;gradle test;y' && build-brief gradle check`},
		{`JAVA_OPTS='a\' gradle test && gradle check`, `JAVA_OPTS='a\' build-brief gradle test && build-brief gradle check`},
		{`echo "a\\" && gradle test`, `echo "a\\" && build-brief gradle test`},
	} {
		t.Run(tc.input, func(t *testing.T) {
			got, changed := ShellCommand(tc.input)
			if !changed || got != tc.want {
				t.Fatalf("ShellCommand(%q) = %q, %t; want %q", tc.input, got, changed, tc.want)
			}
		})
	}
}

func TestShellCommandLeavesNonGradleCommandsAlone(t *testing.T) {
	command := "ls -la"
	rewritten, changed := ShellCommand(command)
	if changed {
		t.Fatalf("expected no rewrite, got %q", rewritten)
	}
	if rewritten != command {
		t.Fatalf("expected original command, got %q", rewritten)
	}
}

func TestShellCommandRewritesGradleInvocation(t *testing.T) {
	rewritten, changed := ShellCommand("gradle clean test")
	if !changed {
		t.Fatal("expected gradle command to be rewritten")
	}
	if rewritten != "build-brief gradle clean test" {
		t.Fatalf("unexpected rewrite: %q", rewritten)
	}
}

func TestShellCommandRewritesGradleWrapperInvocation(t *testing.T) {
	rewritten, changed := ShellCommand("./gradlew --stacktrace test")
	if !changed {
		t.Fatal("expected gradle wrapper command to be rewritten")
	}
	if rewritten != "build-brief ./gradlew --stacktrace test" {
		t.Fatalf("unexpected rewrite: %q", rewritten)
	}
}

func TestShellCommandRewritesCommandChains(t *testing.T) {
	requireUnixShellContext(t)
	rewritten, changed := ShellCommand("which gradle && gradle clean")
	if !changed {
		t.Fatal("expected command chain rewrite")
	}
	if rewritten != "command -v build-brief && build-brief gradle clean" {
		t.Fatalf("unexpected rewrite: %q", rewritten)
	}
}

func TestShellCommandRewritesMultipleGradleSegmentsInCommandChain(t *testing.T) {
	requireUnixShellContext(t)
	rewritten, changed := ShellCommand("gradle test && gradle check")
	if !changed {
		t.Fatal("expected chained gradle commands to be rewritten")
	}
	if rewritten != "build-brief gradle test && build-brief gradle check" {
		t.Fatalf("unexpected rewrite: %q", rewritten)
	}
}

func TestShellCommandSkipsOnlyPipelineSegment(t *testing.T) {
	requireUnixShellContext(t)
	const command = `gradle test|&cat || ./gradlew check -Pnote='a|b'`
	const want = `gradle test|&cat || build-brief ./gradlew check -Pnote='a|b'`
	if got, changed := ShellCommand(command); !changed || got != want {
		t.Fatalf("rewrite %q = %q, %t; want %q", command, got, changed, want)
	}
}

func TestShellCommandPreservesLeadingCommands(t *testing.T) {
	requireUnixShellContext(t)
	rewritten, changed := ShellCommand("cd smoke && ./gradlew test")
	if !changed {
		t.Fatal("expected rewrite in chained command")
	}
	if rewritten != "cd smoke && build-brief ./gradlew test" {
		t.Fatalf("unexpected rewrite: %q", rewritten)
	}
}

func TestShellCommandPreservesEnvPrefix(t *testing.T) {
	requireUnixShellContext(t)
	rewritten, changed := ShellCommand("JAVA_HOME=/tmp/jdk gradle test")
	if !changed {
		t.Fatal("expected env-prefixed command rewrite")
	}
	if rewritten != "JAVA_HOME=/tmp/jdk build-brief gradle test" {
		t.Fatalf("unexpected rewrite: %q", rewritten)
	}
}

func TestShellCommandPreservesQuotedEnvPrefix(t *testing.T) {
	requireUnixShellContext(t)
	rewritten, changed := ShellCommand(`JAVA_OPTS="-Xmx2g -Dfoo=bar" ./gradlew test`)
	if !changed {
		t.Fatal("expected env-prefixed wrapper command rewrite")
	}
	if rewritten != `JAVA_OPTS="-Xmx2g -Dfoo=bar" build-brief ./gradlew test` {
		t.Fatalf("unexpected rewrite: %q", rewritten)
	}
}

func TestShellCommandPreservesMultipleQuotedEnvPrefixes(t *testing.T) {
	requireUnixShellContext(t)
	rewritten, changed := ShellCommand(`JAVA_HOME=/tmp/jdk JAVA_OPTS='-Xmx2g -Dfoo=bar' gradle test`)
	if !changed {
		t.Fatal("expected multiple env-prefixed command rewrite")
	}
	if rewritten != `JAVA_HOME=/tmp/jdk JAVA_OPTS='-Xmx2g -Dfoo=bar' build-brief gradle test` {
		t.Fatalf("unexpected rewrite: %q", rewritten)
	}
}

func TestShellCommandDoesNotRewriteExistingBuildBriefCommand(t *testing.T) {
	command := "build-brief test"
	rewritten, changed := ShellCommand(command)
	if changed {
		t.Fatalf("expected no rewrite, got %q", rewritten)
	}
	if rewritten != command {
		t.Fatalf("expected original command, got %q", rewritten)
	}
}

func TestShellCommandRewritesGradleWithBuildBriefArgument(t *testing.T) {
	command := `build-brief ./gradlew test && ./gradlew check -Pnote=build-brief`
	want := `build-brief ./gradlew test && build-brief ./gradlew check -Pnote=build-brief`
	if runtime.GOOS == "windows" {
		if got, changed := ShellCommand(command); changed || got != command {
			t.Fatalf("changed a Windows chain: %q, %t", got, changed)
		}
		return
	}
	if got, changed := ShellCommand(command); !changed || got != want {
		t.Fatalf("ShellCommand = %q, %t; want %q", got, changed, want)
	}
}

func TestWindowsGradleInvocationsSkipAmbiguousExecutable(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows command rendering")
	}
	const original = "gradle test"
	if cmd, changed := GradleInvocations(original, `C:\someone’s tools\build-brief.exe`); changed || cmd != original {
		t.Fatalf("unexpected rewrite %q", cmd)
	}
}
