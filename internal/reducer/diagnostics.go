package reducer

import (
	"math/bits"
	"strings"
)

const maxDiagnosticEvidence = 3

type diagnosticRule struct {
	ID                    string
	Category              string
	Severity              string
	Summary               string
	Confidence            string
	Priority              int
	Needles               []string // lower case; matched against lowered lines
	NextChecks            []string
	RequiresTestContext   bool
	RequiresKotlinContext bool
}

type diagnosticEvidence map[string][]string

func newDiagnosticEvidence() diagnosticEvidence {
	return make(diagnosticEvidence)
}

func (e diagnosticEvidence) collect(line, lower string) {
	if isDependencyCoordinateNotFound(lower) {
		e.add("dependency_resolution_failure", line)
	}
	diagnosticNeedles.visit(lower, func(ruleID string) { e.add(ruleID, line) })
}

// needleIndex finds the rules whose needles occur in a line in one pass. Most
// positions are rejected by their first two bytes alone. Needles that do not
// fit the index are searched for one at a time.
type needleIndex struct {
	ruleIDs   []string
	second    [256]uint32 // by first byte: set of second bytes, modulo 32
	byFirst   [256][]indexedNeedle
	unindexed []unindexedNeedle
}

type indexedNeedle struct {
	text string
	rule uint64 // bit of the rule's position in ruleIDs
}

type unindexedNeedle struct {
	text   string
	ruleID string
}

const maxIndexedRules = 64

var diagnosticNeedles = newNeedleIndex(diagnosticRules)

func newNeedleIndex(rules []diagnosticRule) *needleIndex {
	index := &needleIndex{}
	for i, rule := range rules {
		index.ruleIDs = append(index.ruleIDs, rule.ID)
		for _, needle := range rule.Needles {
			if i >= maxIndexedRules || len(needle) < 2 {
				index.unindexed = append(index.unindexed, unindexedNeedle{text: needle, ruleID: rule.ID})
				continue
			}
			first := needle[0]
			index.second[first] |= 1 << (needle[1] % 32)
			index.byFirst[first] = append(index.byFirst[first], indexedNeedle{text: needle, rule: 1 << i})
		}
	}
	return index
}

// visit may report a rule twice when it has both indexed and unindexed needles.
func (index *needleIndex) visit(lower string, found func(ruleID string)) {
	var matched uint64
	for i := 0; i+1 < len(lower); i++ {
		if index.second[lower[i]]&(1<<(lower[i+1]%32)) == 0 {
			continue
		}
		for _, needle := range index.byFirst[lower[i]] {
			if matched&needle.rule == 0 && strings.HasPrefix(lower[i:], needle.text) {
				matched |= needle.rule
			}
		}
	}
	for ; matched != 0; matched &= matched - 1 {
		found(index.ruleIDs[bits.TrailingZeros64(matched)])
	}
	for _, needle := range index.unindexed {
		if strings.Contains(lower, needle.text) {
			found(needle.ruleID)
		}
	}
}

func (e diagnosticEvidence) add(id, line string) {
	clean := cleanEvidence(line)
	if containsString(e[id], clean) || len(e[id]) >= maxDiagnosticEvidence {
		return
	}
	e[id] = append(e[id], strings.Clone(clean))
}

var diagnosticRules = []diagnosticRule{
	{
		ID:         "antigravity_gradle_connection",
		Category:   "environment",
		Severity:   "error",
		Summary:    "Gradle could not connect to its daemon or test worker",
		Confidence: "high",
		Priority:   5,
		NextChecks: []string{"Check whether the Antigravity sandbox blocks local connections. If it does, request approval to run this command outside the sandbox."},
	},
	{
		ID:         "android_sdk_license",
		Category:   "android_sdk",
		Severity:   "error",
		Summary:    "Android SDK license failure",
		Confidence: "high",
		Priority:   10,
		Needles:    []string{"licences have not been accepted", "licenses have not been accepted", "failed to install the following android sdk packages"},
		NextChecks: []string{"Accept Android SDK licenses for the configured SDK", "Verify ANDROID_HOME or sdk.dir points at the SDK used by Gradle"},
	},
	{
		ID:         "android_sdk_missing",
		Category:   "android_sdk",
		Severity:   "error",
		Summary:    "Android SDK location missing",
		Confidence: "high",
		Priority:   11,
		Needles:    []string{"sdk location not found", "android sdk location not found", "failed to find target with hash string", "sdk directory", "android_home"},
		NextChecks: []string{"Verify ANDROID_HOME or local.properties sdk.dir", "Install the required Android SDK platform/build-tools"},
	},
	{
		ID:         "dependency_resolution_failure",
		Category:   "dependency_resolution",
		Severity:   "error",
		Summary:    "Dependency resolution failure",
		Confidence: "high",
		Priority:   20,
		Needles:    []string{"could not resolve all files for configuration", "could not resolve all dependencies", "could not find dependency", "could not get", "could not head", "no matching variant of"},
		NextChecks: []string{"Check dependency coordinates and versions", "Check repositories, credentials, and network/proxy access"},
	},
	{
		ID:         "kotlin_daemon_failure",
		Category:   "kotlin",
		Severity:   "error",
		Summary:    "Kotlin compiler daemon failure",
		Confidence: "high",
		Priority:   30,
		Needles:    []string{"could not connect to kotlin compile daemon", "daemon compilation failed", "kotlin compile daemon"},
		NextChecks: []string{"Inspect Gradle/Kotlin JVM args", "Recover daemon state directly: ./gradlew --stop (or gradlew.bat --stop on Windows), or gradle --stop for system/explicit Gradle; then retry build-brief", "If needed, run Gradle directly without the daemon: ./gradlew --no-daemon <task> (or gradlew.bat --no-daemon <task> on Windows), or gradle --no-daemon <task>"},
	},
	{
		ID:                    "kotlin_oom",
		Category:              "kotlin",
		Severity:              "error",
		Summary:               "Kotlin compiler out of memory",
		Confidence:            "high",
		Priority:              31,
		Needles:               []string{"java.lang.outofmemoryerror", "kotlin daemon is out of memory", "gc overhead limit exceeded"},
		NextChecks:            []string{"Inspect org.gradle.jvmargs and kotlin daemon JVM args", "Check recent source/generated-code growth before increasing heap"},
		RequiresKotlinContext: true,
	},
	{
		ID:         "android_gradle_plugin_error",
		Category:   "android_gradle_plugin",
		Severity:   "error",
		Summary:    "Android Gradle Plugin error",
		Confidence: "medium",
		Priority:   40,
		Needles:    []string{"android gradle plugin", "com.android.tools.build:gradle", "requires a newer compilesdk", "minimum supported gradle version"},
		NextChecks: []string{"Check AGP, Gradle, JDK, and compileSdk compatibility", "Inspect plugin versions in build.gradle/settings.gradle"},
	},
	{
		ID:         "configuration_cache_failure",
		Category:   "configuration_cache",
		Severity:   "error",
		Summary:    "Configuration cache failure",
		Confidence: "medium",
		Priority:   45,
		Needles:    []string{"configuration cache problems found", "configuration cache problems", "problems were found storing the configuration cache", "cannot serialize object of type", "configuration cache state could not be cached"},
		NextChecks: []string{"Open the configuration cache report if present", "Inspect tasks/plugins that access unsupported Gradle APIs at configuration time"},
	},
	{
		ID:         "lint_failure",
		Category:   "lint",
		Severity:   "error",
		Summary:    "Lint failure",
		Confidence: "medium",
		Priority:   50,
		Needles:    []string{"lint found fatal errors", "lint found errors", "abort on error", "lint-results", "lintvital"},
		NextChecks: []string{"Open the lint report", "Fix or intentionally baseline the reported lint issues"},
	},
	{
		ID:                  "flaky_test_failure",
		Category:            "test",
		Severity:            "error",
		Summary:             "Potential flaky test failure",
		Confidence:          "low",
		Priority:            60,
		Needles:             []string{"timed out", "timeout", "connection reset", "refused", "flaky", "race condition"},
		NextChecks:          []string{"Inspect test logs and timing-sensitive setup", "Rerun the failed test to confirm whether the failure is reproducible"},
		RequiresTestContext: true,
	},
}

func Diagnose(evidence diagnosticEvidence, summary Summary) []Diagnostic {
	if summary.Success {
		return nil
	}
	diagnostics := make([]Diagnostic, 0)
	for _, rule := range diagnosticRules {
		if rule.RequiresTestContext && !hasTestContext(summary) {
			continue
		}
		if rule.RequiresKotlinContext && !hasKotlinContext(summary, evidence) {
			continue
		}
		ruleEvidence := append([]string{}, evidence[rule.ID]...)
		if len(ruleEvidence) == 0 && len(rule.Needles) > 0 {
			ruleEvidence = matchingEvidence(summary.ImportantLines, rule.Needles)
		}
		if len(ruleEvidence) == 0 {
			continue
		}
		diagnostics = append(diagnostics, Diagnostic{
			ID:         rule.ID,
			Category:   rule.Category,
			Severity:   rule.Severity,
			Summary:    rule.Summary,
			Evidence:   ruleEvidence,
			NextChecks: append([]string{}, rule.NextChecks...),
			Confidence: rule.Confidence,
		})
	}
	if len(diagnostics) == 0 && len(summary.FailedTests) > 0 {
		diagnostics = append(diagnostics, Diagnostic{
			ID:         "test_failure",
			Category:   "test",
			Severity:   "error",
			Summary:    "Test failure",
			Evidence:   genericTestEvidence(summary),
			NextChecks: []string{"Inspect the failing test report", "Use the test name to rerun the smallest failing test scope"},
			Confidence: "medium",
		})
	}
	return diagnostics
}

func genericTestEvidence(summary Summary) []string {
	evidence := make([]string, 0, maxDiagnosticEvidence)
	for _, line := range summary.ImportantLines {
		trimmed := cleanEvidence(line)
		if trimmed == "" || isGenericTestEvidenceNoise(trimmed) || containsString(evidence, trimmed) {
			continue
		}
		evidence = append(evidence, trimmed)
		if len(evidence) >= maxDiagnosticEvidence {
			return evidence
		}
	}
	if len(evidence) > 0 {
		return evidence
	}
	return firstN(summary.FailedTests, maxDiagnosticEvidence)
}

func isGenericTestEvidenceNoise(line string) bool {
	return strings.HasPrefix(line, "BUILD FAILED") ||
		strings.HasPrefix(line, "FAILURE:") ||
		strings.HasPrefix(line, "* What went wrong:") ||
		strings.HasPrefix(line, "Execution failed for task ") ||
		strings.HasSuffix(line, " FAILED")
}

func hasTestContext(summary Summary) bool {
	if len(summary.FailedTests) > 0 {
		return true
	}
	for _, task := range summary.FailedTasks {
		if strings.Contains(strings.ToLower(task), "test") {
			return true
		}
	}
	return false
}

func hasKotlinContext(summary Summary, evidence diagnosticEvidence) bool {
	for _, task := range summary.FailedTasks {
		if strings.Contains(strings.ToLower(task), "kotlin") {
			return true
		}
	}
	for _, line := range append(append([]string{}, summary.ImportantLines...), evidence["kotlin_oom"]...) {
		if strings.Contains(strings.ToLower(line), "kotlin") {
			return true
		}
	}
	return false
}

func matchingEvidence(lines []string, needles []string) []string {
	seen := map[string]struct{}{}
	evidence := make([]string, 0, maxDiagnosticEvidence)
	for _, line := range lines {
		lower := strings.ToLower(line)
		for _, needle := range needles {
			if strings.Contains(lower, needle) {
				clean := cleanEvidence(line)
				if _, ok := seen[clean]; ok {
					break
				}
				seen[clean] = struct{}{}
				evidence = append(evidence, clean)
				if len(evidence) >= maxDiagnosticEvidence {
					return evidence
				}
				break
			}
		}
	}
	return evidence
}

func isDependencyCoordinateNotFound(lower string) bool {
	_, tail, found := strings.Cut(lower, "could not find ")
	if !found || strings.Contains(lower, "could not find method ") {
		return false
	}
	return strings.Count(tail, ":") >= 2
}

func containsString(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}

func cleanEvidence(line string) string {
	line = strings.TrimSpace(line)
	line = strings.TrimPrefix(line, "> ")
	line = strings.TrimPrefix(line, "e: ")
	line = strings.TrimRight(line, ".")
	return line
}

func firstN(items []string, n int) []string {
	if len(items) <= n {
		return append([]string{}, items...)
	}
	return append([]string{}, items[:n]...)
}
