package reducer

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"build-brief/internal/gradle"
	"build-brief/internal/runner"
)

func TestToLowerScratchMatchesStringsToLower(t *testing.T) {
	buf := make([]byte, 0, 8)
	samples := []string{
		"",
		"already lowercase 123",
		"> Task :app:compileDebugKotlin UP-TO-DATE",
		"W: File.KT:12:5 Deprecated",
		"Größe: ÜBER /tmp/App.JAR",
		"ASCII prefix then café UPPER",
		strings.Repeat("AbCdEf", 200),
	}
	for _, s := range samples {
		var got string
		got, buf = toLowerScratch(s, buf)
		want := strings.ToLower(s)
		if got != want {
			t.Fatalf("toLowerScratch(%q) = %q, want %q", s, got, want)
		}
	}
}

func TestReadLogLinesZeroCopyHandlesCRLFAndTruncation(t *testing.T) {
	longLine := strings.Repeat("a", maxReducerLineBytes+256)
	input := "first line\r\nsecond line\n" + longLine + "\r\nlast line without newline"
	reader := bufio.NewReaderSize(strings.NewReader(input), 64)
	type seen struct {
		text      string
		truncated bool
		dropped   int64
	}
	var got []seen
	err := readLogLines(reader, func(raw []byte, truncated bool, dropped int64) error {
		got = append(got, seen{text: string(raw), truncated: truncated, dropped: dropped})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("expected 4 lines, got %d", len(got))
	}
	if got[0].text != "first line" || got[1].text != "second line" || got[3].text != "last line without newline" {
		t.Fatalf("unexpected lines: %+v", got)
	}
	if !got[2].truncated || len(got[2].text) != maxReducerLineBytes || got[2].dropped != 256 {
		t.Fatalf("unexpected truncation metadata: len=%d truncated=%v dropped=%d", len(got[2].text), got[2].truncated, got[2].dropped)
	}
}

func TestReadLogLinesSplitCRLFAcrossFragments(t *testing.T) {
	// With a 64-byte bufio.Reader, maxReducerLineBytes+63 content bytes plus
	// "\r\n" splits '\r' at the end of a full 64-byte fragment and '\n' alone
	// in the next fragment. Both terminator bytes must be excluded.
	splitTruncated := strings.Repeat("a", maxReducerLineBytes+63) + "\r\n"
	// A '\r' at a 64-byte boundary followed by 'x' must stay in content.
	splitContentCR := strings.Repeat("b", 63) + "\rx\n"
	// A trailing '\r' at EOF after a 64-byte boundary must stay in content.
	splitEOFCR := strings.Repeat("c", 63) + "\r"

	input := splitTruncated + splitContentCR + splitEOFCR
	reader := bufio.NewReaderSize(strings.NewReader(input), 64)
	type seen struct {
		text      string
		truncated bool
		dropped   int64
	}
	var got []seen
	err := readLogLines(reader, func(raw []byte, truncated bool, dropped int64) error {
		got = append(got, seen{text: string(raw), truncated: truncated, dropped: dropped})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("expected 3 lines, got %d", len(got))
	}
	if !got[0].truncated || len(got[0].text) != maxReducerLineBytes || got[0].dropped != 63 {
		t.Fatalf("split CRLF dropped mismatch: truncated=%v len=%d dropped=%d (want 63)", got[0].truncated, len(got[0].text), got[0].dropped)
	}
	if got[1].truncated || got[1].text != strings.Repeat("b", 63)+"\rx" {
		t.Fatalf("split content CR mismatch: truncated=%v text=%q", got[1].truncated, got[1].text)
	}
	if got[2].truncated || got[2].text != strings.Repeat("c", 63)+"\r" {
		t.Fatalf("split EOF CR mismatch: truncated=%v text=%q", got[2].truncated, got[2].text)
	}
}

func TestReduceClonesRetainedFieldsAcrossBufferReuse(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "build.log")
	var b strings.Builder
	b.WriteString("w: file:///tmp/First.kt:1:1 warning: unique warning one\n")
	b.WriteString("Configuration cache entry reused.\n")
	b.WriteString("See the complete report at file:///tmp/cc-report.html\n")
	b.WriteString("Publishing build scan...\n")
	b.WriteString("https://gradle.com/s/abcdef123456\n")
	// Overwrite the 64KB bufio buffer many times after retaining lines above.
	for i := 0; i < 4000; i++ {
		b.WriteString("> Task :mod:compileDebugKotlin UP-TO-DATE padding padding padding padding\n")
	}
	b.WriteString("BUILD SUCCESSFUL in 1s\n")
	if err := os.WriteFile(logPath, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	sum, err := ReduceWithOptions(
		gradle.Command{ProjectDir: dir, Args: []string{"assembleDebug"}},
		runner.Result{ExitCode: 0, RawLogPath: logPath},
		Options{},
	)
	if err != nil {
		t.Fatal(err)
	}
	if sum.BuildStatusLine != "BUILD SUCCESSFUL in 1s" {
		t.Fatalf("corrupted BuildStatusLine: %q", sum.BuildStatusLine)
	}
	if sum.ConfigCacheStatus != "reused" {
		t.Fatalf("corrupted ConfigCacheStatus: %q", sum.ConfigCacheStatus)
	}
	if sum.ConfigCacheReportURL != "file:///tmp/cc-report.html" {
		t.Fatalf("corrupted ConfigCacheReportURL: %q", sum.ConfigCacheReportURL)
	}
	if len(sum.Warnings) != 1 || sum.Warnings[0] != "w: file:///tmp/First.kt:1:1 warning: unique warning one" {
		t.Fatalf("corrupted Warnings: %v", sum.Warnings)
	}
	if len(sum.BuildScanURLs) != 1 || sum.BuildScanURLs[0] != "https://gradle.com/s/abcdef123456" {
		t.Fatalf("corrupted BuildScanURLs: %v", sum.BuildScanURLs)
	}
	if len(sum.Diagnostics) != 0 {
		t.Fatalf("expected no diagnostics on passing build, got %+v", sum.Diagnostics)
	}
}
