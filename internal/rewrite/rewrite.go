package rewrite

import (
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	gradleCheckPattern             = regexp.MustCompile(`^(?:which|command\s+-v)\s+(?:gradle|\.{0,2}/gradlew(?:\.bat)?|gradlew(?:\.bat)?)$`)
	gradleCommandPattern           = regexp.MustCompile(`^(?:gradle|\.{0,2}/gradlew(?:\.bat)?|gradlew(?:\.bat)?)(?:\s+(.*))?$`)
	powerShellGradleCheckPattern   = regexp.MustCompile(`(?i)^(?:which|command\s+-v|Get-Command(?:\s+-Name)?)\s+(?:gradle|\.{0,2}[/\\]gradlew(?:\.bat)?|gradlew(?:\.bat)?)$`)
	powerShellGradleCommandPattern = regexp.MustCompile(`(?i)^(?:gradle|\.{0,2}[/\\]gradlew(?:\.bat)?|gradlew(?:\.bat)?)(?:\s+(.*))?$`)
)

type part struct {
	text        string
	isSeparator bool
	hasPipe     bool
	stopParsing bool
}

// HasPowerShellStopParsing reports an unquoted stop-parsing token outside comments.
func HasPowerShellStopParsing(command string) bool {
	for _, part := range splitCommandChain(command, '`') {
		if part.stopParsing {
			return true
		}
	}
	return false
}

// AmbiguousPipeline checks that both shells see the same command
// boundaries and pipelines when a command contains a pipe character.
func AmbiguousPipeline(command string) bool {
	if !strings.Contains(command, "|") {
		return false
	}
	bash, ps := splitCommandChain(command, '\\'), splitCommandChain(command, '`')
	return bash == nil || ps == nil || !slices.EqualFunc(bash, ps, func(a, b part) bool {
		a.text, b.text = trimShellSpace(a.text), trimShellSpace(b.text)
		return a == b
	})
}

func ShellCommand(command string) (string, bool) {
	return shellCommand(command, "build-brief", "command -v build-brief", '\\')
}

// ShellCommandWithExecutable renders generated segments with an absolute executable.
func ShellCommandWithExecutable(command, executable string) (string, bool) {
	quoted := ShellExecutable(executable)
	return shellCommand(command, quoted, "command -v "+quoted, '\\')
}

// GradleInvocations rewrites Gradle launches for the host, leaving executable
// lookups untouched so a conditional command still tests for Gradle itself.
func GradleInvocations(command, executable string) (string, bool) {
	if runtime.GOOS == "windows" {
		// PowerShell also treats typographic single quotes as delimiters.
		if strings.ContainsAny(executable, "‘’‚‛") {
			return command, false
		}
		return shellCommand(command, PowerShellExecutable(executable), "", '`')
	}
	return shellCommand(command, ShellExecutable(executable), "", '\\')
}

// ShellExecutable quotes an executable path for Bash.
func ShellExecutable(executable string) string {
	quoted := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`, "`", "\\`").Replace(executable)
	return `"` + quoted + `"`
}

// PowerShellCommandWithExecutable renders the executable with PowerShell's call operator.
func PowerShellCommandWithExecutable(command, executable string) (string, bool) {
	quoted := PowerShellExecutable(executable)
	return shellCommand(command, quoted, "Get-Command -Name "+strings.TrimPrefix(quoted, "& "), '`')
}

// PowerShellExecutable quotes an executable path with PowerShell's call operator.
func PowerShellExecutable(executable string) string {
	return "& '" + strings.ReplaceAll(executable, "'", "''") + "'"
}

// HasNativeWindowsWrapper checks native wrapper paths at Bash-compatible statement boundaries.
func HasNativeWindowsWrapper(command string) bool {
	for _, part := range splitCommandChain(command, '\\') {
		segment := strings.TrimSpace(part.text)
		fields := strings.Fields(segment)
		if part.isSeparator || len(fields) == 0 {
			continue
		}
		invocation := powerShellGradleCommandPattern.MatchString(segment)
		lookup := powerShellGradleCheckPattern.MatchString(segment)
		if (invocation && strings.Contains(fields[0], `\`)) ||
			(lookup && strings.Contains(fields[len(fields)-1], `\`)) {
			if _, changed := PowerShellCommandWithExecutable(segment, "build-brief"); changed {
				return true
			}
		}
	}
	return false
}

func shellCommand(command, executable, lookup string, escape byte) (string, bool) {
	original := command
	command = strings.TrimLeftFunc(command, unicode.IsSpace)
	trimmedRight := strings.TrimRightFunc(command, unicode.IsSpace)
	lineBreak := strings.IndexAny(command[len(trimmedRight):], "\r\n")
	if lineBreak >= 0 {
		// Keep spaces before the line ending, which may be escaped argument data.
		command = command[:len(trimmedRight)+lineBreak]
	}
	if strings.TrimSpace(command) == "" {
		return original, false
	}
	// shortcut: leave multiline scripts unchanged until statement breaks can be preserved.
	trailingEscapes := len(command) - len(strings.TrimRight(command, string(escape)))
	if strings.ContainsAny(command, "\r\n") || (lineBreak >= 0 && trailingEscapes%2 == 1) {
		return original, false
	}

	parts := splitCommandChain(command, escape)
	// shortcut: leave Windows chains unchanged until their directory and environment can be tracked.
	if runtime.GOOS == "windows" {
		segments := 0
		for _, part := range parts {
			segment := strings.TrimSpace(part.text)
			if !part.isSeparator && segment != "" && !strings.HasPrefix(segment, "#") {
				segments++
			}
		}
		if segments > 1 {
			return original, false
		}
	}
	changed := false
	for i := range parts {
		if parts[i].isSeparator || parts[i].hasPipe {
			continue
		}

		rewritten, partChanged := rewriteSegment(parts[i].text, executable, lookup, escape)
		if partChanged {
			parts[i].text = rewritten
			changed = true
		}
	}

	if !changed {
		return original, false
	}

	return joinCommandChain(parts, escape), true
}

func rewriteSegment(segment, executable, lookup string, escape byte) (string, bool) {
	trimmed := trimShellSpace(segment)
	unchanged, leading := trimmed, ""
	if escape == '`' {
		trimmed = strings.TrimLeftFunc(segment, unicode.IsSpace)
		unchanged, leading = segment, segment[:len(segment)-len(trimmed)]
	}
	if trimmed == "" {
		return unchanged, false
	}

	envPrefix, remainder := "", trimmed
	checkPattern, commandPattern := gradleCheckPattern, gradleCommandPattern
	if escape == '`' {
		checkPattern, commandPattern = powerShellGradleCheckPattern, powerShellGradleCommandPattern
	} else {
		envPrefix, remainder = splitEnvPrefix(trimmed)
		if runtime.GOOS == "windows" && envPrefix != "" {
			return unchanged, false
		}
	}

	isCheck := lookup != "" && checkPattern.MatchString(remainder)
	matches := commandPattern.FindStringSubmatch(remainder)
	if !isCheck && matches == nil {
		return unchanged, false
	}

	fields := strings.Fields(remainder)
	gradleExecutable := fields[0]
	if isCheck {
		gradleExecutable = fields[len(fields)-1]
	}
	// shortcut: leave batch launchers unchanged until the runner supports their interpreter.
	resolved := gradleExecutable
	if runtime.GOOS == "windows" {
		// Keep candidates rejected by the runner, including exec.ErrDot, unchanged.
		if path, err := exec.LookPath(gradleExecutable); path != "" {
			if err != nil {
				return unchanged, false
			}
			resolved = path
		}
	}
	if ext := strings.ToLower(filepath.Ext(resolved)); ext == ".bat" || ext == ".cmd" {
		return unchanged, false
	}
	// The runner requires an explicit path to exist without adding a PATHEXT suffix.
	if runtime.GOOS == "windows" && strings.ContainsAny(gradleExecutable, `/\`) &&
		filepath.Ext(gradleExecutable) == "" && filepath.Ext(resolved) != "" {
		return unchanged, false
	}
	if isCheck {
		return leading + combineSegment(envPrefix, lookup), true
	}
	rewritten := executable
	rewritten += " " + gradleExecutable
	rest := matches[1]
	if escape != '`' {
		rest = trimShellSpace(rest)
	}
	if rest != "" {
		rewritten += " " + rest
	}

	return leading + combineSegment(envPrefix, rewritten), true
}

func combineSegment(prefix, command string) string {
	if prefix == "" {
		return command
	}
	return prefix + " " + command
}

func splitEnvPrefix(segment string) (string, string) {
	index := 0
	consumed := 0
	for {
		index = skipShellWhitespace(segment, index)
		if index >= len(segment) {
			break
		}

		end := shellTokenEnd(segment, index)
		token := segment[index:end]
		if !isEnvAssignmentToken(token) {
			break
		}

		consumed = end
		index = end
	}

	if consumed == 0 {
		return "", trimShellSpace(segment)
	}

	return strings.TrimSpace(segment[:consumed]), trimShellSpace(segment[consumed:])
}

// trimShellSpace preserves trailing whitespace when Bash escapes its first character.
func trimShellSpace(text string) string {
	end := len(strings.TrimRightFunc(text, unicode.IsSpace))
	escapes := end - len(strings.TrimRight(text[:end], `\`))
	if escapes%2 == 1 && end < len(text) {
		end = len(text)
	}
	return strings.TrimLeftFunc(text[:end], unicode.IsSpace)
}

func skipShellWhitespace(text string, index int) int {
	for index < len(text) {
		switch text[index] {
		case ' ', '\t':
			index++
		default:
			return index
		}
	}
	return index
}

func shellTokenEnd(text string, start int) int {
	inSingleQuote := false
	inDoubleQuote := false
	escaped := false

	for i := start; i < len(text); i++ {
		ch := text[i]
		if escaped {
			escaped = false
			continue
		}

		switch ch {
		case '\\':
			escaped = !inSingleQuote
			continue
		case '\'':
			if !inDoubleQuote {
				inSingleQuote = !inSingleQuote
			}
		case '"':
			if !inSingleQuote {
				inDoubleQuote = !inDoubleQuote
			}
		}

		if !inSingleQuote && !inDoubleQuote && (ch == ' ' || ch == '\t') {
			return i
		}
	}

	return len(text)
}

func isEnvAssignmentToken(token string) bool {
	equalsIndex := strings.IndexByte(token, '=')
	if equalsIndex <= 0 {
		return false
	}

	return isEnvVarName(token[:equalsIndex])
}

func isEnvVarName(name string) bool {
	if name == "" {
		return false
	}

	for i := 0; i < len(name); i++ {
		ch := name[i]
		if i == 0 {
			if (ch < 'A' || ch > 'Z') && (ch < 'a' || ch > 'z') && ch != '_' {
				return false
			}
			continue
		}
		if (ch < 'A' || ch > 'Z') && (ch < 'a' || ch > 'z') && (ch < '0' || ch > '9') && ch != '_' {
			return false
		}
	}

	return true
}

func joinCommandChain(parts []part, escape byte) string {
	var builder strings.Builder
	for _, part := range parts {
		if escape == '`' {
			builder.WriteString(part.text)
			continue
		}
		if builder.Len() > 0 {
			builder.WriteByte(' ')
		}
		builder.WriteString(trimShellSpace(part.text))
	}
	return builder.String()
}

func splitCommandChain(command string, escape byte) []part {
	var parts []part
	var builder strings.Builder
	inSingleQuote := false
	inDoubleQuote := false
	escaped := false
	atTokenStart := true
	afterRedirection := false
	var segment part

	flushSegment := func() {
		segment.text = builder.String()
		if escape != '`' {
			segment.text = trimShellSpace(segment.text)
		}
		builder.Reset()
		if segment.text != "" {
			parts = append(parts, segment)
		}
		segment = part{}
	}

	for i := 0; i < len(command); i++ {
		ch := command[i]

		// Stop at unsupported PowerShell quotes only in the parsed part of the line.
		if escape == '`' && ch >= utf8.RuneSelf {
			r, _ := utf8.DecodeRuneInString(command[i:])
			if strings.ContainsRune("‘’‚‛“”„‟", r) {
				return nil
			}
		}
		if escaped {
			builder.WriteByte(ch)
			escaped = false
			atTokenStart = false
			afterRedirection = false
			continue
		}

		// shortcut: leave compound syntax unchanged until its nested grammar is parsed.
		if !inSingleQuote {
			if ch == '$' && i+1 < len(command) {
				next := command[i+1]
				if strings.ContainsRune("([{", rune(next)) || (!inDoubleQuote && strings.ContainsRune(`'"`, rune(next))) {
					return nil
				}
			}
			if (escape == '\\' && ch == '`') || (!inDoubleQuote && (strings.ContainsRune("(){}", rune(ch)) || strings.HasPrefix(command[i:], "<#") || (atTokenStart && strings.HasPrefix(command[i:], "[[")))) {
				return nil
			}
		}

		switch ch {
		case escape:
			escaped = !inSingleQuote
			builder.WriteByte(ch)
			atTokenStart = false
			afterRedirection = false
			continue
		case '\'':
			if !inDoubleQuote {
				inSingleQuote = !inSingleQuote
			}
		case '"':
			if !inSingleQuote {
				inDoubleQuote = !inDoubleQuote
			}
		}

		if !inSingleQuote && !inDoubleQuote {
			if ch == '#' && atTokenStart {
				builder.WriteString(command[i:])
				break
			}
			if escape == '`' && atTokenStart && strings.HasPrefix(command[i:], "--%") &&
				(i+3 == len(command) || strings.ContainsRune(" \t", rune(command[i+3]))) {
				segment.stopParsing = true
				segment.hasPipe = segment.hasPipe || strings.Contains(command[i:], "|")
				builder.WriteString(command[i:])
				break
			}
			if ch == ';' {
				flushSegment()
				parts = append(parts, part{text: ";", isSeparator: true})
				atTokenStart = true
				afterRedirection = false
				continue
			}
			if i+1 < len(command) {
				next := command[i+1]
				if ch == '&' && next == '&' {
					flushSegment()
					parts = append(parts, part{text: "&&", isSeparator: true})
					i++
					atTokenStart = true
					continue
				}
				if ch == '|' && next == '|' {
					flushSegment()
					parts = append(parts, part{text: "||", isSeparator: true})
					i++
					atTokenStart = true
					continue
				}
			}
			if ch == '|' {
				segment.hasPipe = true
			}
			if runtime.GOOS == "windows" && ch == '&' && !afterRedirection &&
				(i+1 == len(command) || command[i+1] != '>') && strings.TrimSpace(builder.String()) != "" {
				return nil
			}
		}

		builder.WriteByte(ch)
		atTokenStart = !inSingleQuote && !inDoubleQuote && strings.ContainsRune(" \t&|", rune(ch))
		afterRedirection = !inSingleQuote && !inDoubleQuote && (ch == '>' || ch == '<')
	}

	if inSingleQuote || inDoubleQuote {
		return nil
	}
	flushSegment()
	return parts
}
