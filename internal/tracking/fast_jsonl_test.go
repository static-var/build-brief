package tracking

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"build-brief/internal/gradle"
)

func TestParseCanonicalRecordMatchesJSONUnmarshal(t *testing.T) {
	cases := []struct {
		name     string
		line     string
		wantFast bool
	}{
		{
			name:     "standard UTC record",
			line:     `{"timestamp":"2026-03-01T12:34:56.123456Z","project_path":"/tmp/app","command":"v2:gradle test","mode":"human","success":true,"raw_tokens":1000,"emitted_tokens":50,"saved_tokens":950,"savings_pct":95.0,"failed_tasks":0,"passed_tests":12,"failed_tests":0,"raw_log_path":"/tmp/logs/1.log"}`,
			wantFast: true,
		},
		{
			name:     "positive timezone offset",
			line:     `{"timestamp":"2026-03-01T12:34:56+05:30","project_path":"/tmp/app","command":"v2:gradle build","mode":"human","success":false,"raw_tokens":500,"emitted_tokens":100,"saved_tokens":400,"savings_pct":80.0,"failed_tasks":1}`,
			wantFast: true,
		},
		{
			name:     "negative zero offset",
			line:     `{"timestamp":"2026-03-01T12:34:56-00:00","project_path":"/tmp/app","command":"v2:gradle build","mode":"human","success":true}`,
			wantFast: true,
		},
		{
			name:     "duplicate command key falls back",
			line:     `{"timestamp":"2026-03-01T12:34:56Z","command":"gradle -Psecret=1","command":"v2:gradle test","mode":"human","success":true}`,
			wantFast: false,
		},
		{
			name:     "escaped string falls back",
			line:     `{"timestamp":"2026-03-01T12:34:56Z","project_path":"C:\\Users\\dev\\app","command":"v2:gradle test","mode":"human","success":true}`,
			wantFast: false,
		},
		{
			name:     "non-ascii falls back",
			line:     `{"timestamp":"2026-03-01T12:34:56Z","project_path":"/Users/josé/app","command":"v2:gradle test","mode":"human","success":true}`,
			wantFast: false,
		},
		{
			name:     "unknown key falls back",
			line:     `{"timestamp":"2026-03-01T12:34:56Z","extra":1}`,
			wantFast: false,
		},
		{
			name:     "invalid calendar date falls back",
			line:     `{"timestamp":"2026-02-30T12:34:56Z"}`,
			wantFast: false,
		},
		{
			name:     "leading zero float falls back",
			line:     `{"savings_pct":01.5}`,
			wantFast: false,
		},
		{
			name:     "trailing comma falls back",
			line:     `{"success":true,}`,
			wantFast: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var fast Record
			var tzOff int
			var tzLoc *time.Location
			ok := parseCanonicalRecord([]byte(tc.line), &fast, &tzOff, &tzLoc)
			if ok != tc.wantFast {
				t.Fatalf("parseCanonicalRecord ok=%v, want %v", ok, tc.wantFast)
			}
			if !ok {
				return
			}
			var ref Record
			if err := json.Unmarshal([]byte(tc.line), &ref); err != nil {
				t.Fatalf("fast parser accepted line that json.Unmarshal rejected: %v", err)
			}
			if !fast.Timestamp.Equal(ref.Timestamp) {
				t.Fatalf("timestamp mismatch: fast=%v ref=%v", fast.Timestamp, ref.Timestamp)
			}
			fast.Timestamp, ref.Timestamp = time.Time{}, time.Time{}
			if fast != ref {
				t.Fatalf("record mismatch:\nfast=%+v\nref =%+v", fast, ref)
			}
		})
	}
}

func FuzzParseCanonicalRecord(f *testing.F) {
	f.Add([]byte(`{"timestamp":"2026-03-01T12:34:56Z","project_path":"/tmp/a","command":"v2:gradle test","mode":"human","success":true,"raw_tokens":10,"emitted_tokens":2,"saved_tokens":8,"savings_pct":80.0}`))
	f.Add([]byte(`{"timestamp":"2026-02-29T00:00:00+05:30","raw_tokens":-5,"savings_pct":-0.5}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		var fast Record
		var tzOff int
		var tzLoc *time.Location
		if !parseCanonicalRecord(data, &fast, &tzOff, &tzLoc) {
			return
		}
		var ref Record
		if err := json.Unmarshal(data, &ref); err != nil {
			t.Fatalf("fast parser accepted invalid JSON %q: %v", data, err)
		}
		if !fast.Timestamp.Equal(ref.Timestamp) {
			t.Fatalf("timestamp mismatch on %q: fast=%v ref=%v", data, fast.Timestamp, ref.Timestamp)
		}
		fast.Timestamp, ref.Timestamp = time.Time{}, time.Time{}
		if fast != ref {
			t.Fatalf("record mismatch on %q:\nfast=%+v\nref =%+v", data, fast, ref)
		}
	})
}

func TestLoadReportRecordedPeriodUsesLocalCalendarDays(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, ".config"))
	t.Setenv("APPDATA", dir)

	path, err := dbPath()
	if err != nil {
		t.Fatal(err)
	}
	baseDay := time.Date(2026, 3, 15, 8, 0, 0, 0, time.Local)
	laterSameDay := time.Date(2026, 3, 15, 22, 30, 0, 0, time.Local)
	// Same instant expressed with an explicit UTC offset that would have a
	// different calendar date in another timezone if not normalized to time.Local.
	offsetSameLocalDay := laterSameDay.In(time.FixedZone("PLUS12", 12*3600))

	recs := []Record{
		{Timestamp: baseDay, ProjectPath: "/tmp/p", Command: "v2:gradle test", Mode: "human", Success: true, RawTokens: 100, EmittedTokens: 10, SavedTokens: 90, SavingsPct: 90},
		{Timestamp: offsetSameLocalDay, ProjectPath: "/tmp/p", Command: "v2:gradle test", Mode: "human", Success: true, RawTokens: 100, EmittedTokens: 10, SavedTokens: 90, SavingsPct: 90},
	}
	if err := writeRecords(path, recs); err != nil {
		t.Fatal(err)
	}

	report, err := LoadReport("", false)
	if err != nil {
		t.Fatal(err)
	}
	want := periodFor(recs).String()
	got := report.recordedPeriod.String()
	if got != want {
		t.Fatalf("recordedPeriod mismatch: got %q, want %q", got, want)
	}
	if strings.Contains(got, " to ") {
		t.Fatalf("expected single-day period for same local day, got %q", got)
	}
}

func TestRecordRunScrubsDuplicateCommandFieldsAndPreservesHardLinkTarget(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, ".config"))
	t.Setenv("APPDATA", dir)

	path, err := dbPath()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	dupLine := fmt.Sprintf(`{"timestamp":%q,"project_path":"/tmp/p","command":"gradle -PapiToken=supersecret","command":"v2:gradle test","mode":"human","success":true,"raw_tokens":100,"emitted_tokens":10,"saved_tokens":90,"savings_pct":90}`, now.Format(time.RFC3339Nano)) + "\n"
	if err := os.WriteFile(path, []byte(dupLine), 0o600); err != nil {
		t.Fatal(err)
	}

	altLink := filepath.Join(filepath.Dir(path), "hardlink-copy.jsonl")
	hasHardLink := os.Link(path, altLink) == nil

	if err := RecordRun(Record{
		Timestamp:     now.Add(time.Minute),
		ProjectPath:   "/tmp/p",
		Command:       "gradle check",
		Mode:          "human",
		Success:       true,
		RawTokens:     200,
		EmittedTokens: 20,
		SavedTokens:   180,
		SavingsPct:    90,
	}); err != nil {
		t.Fatalf("RecordRun: %v", err)
	}

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(after), "supersecret") {
		t.Fatalf("expected duplicate sensitive command field to be scrubbed, got %s", string(after))
	}
	if hasHardLink {
		altContent, err := os.ReadFile(altLink)
		if err != nil {
			t.Fatal(err)
		}
		if string(altContent) != dupLine {
			t.Fatalf("atomic compaction must not mutate alternate hard link contents")
		}
	}
}

func TestHistoryRecoversAfterOversizedLine(t *testing.T) {
	setTrackingEnv(t)
	path, err := dbPath()
	if err != nil {
		t.Fatal(err)
	}
	record := Record{Timestamp: time.Now(), Command: "gradle test", SavedTokens: 43}
	line, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	// The tail of the oversized line looks like valid JSON on its own.
	history := strings.Repeat("x", 2*maxHistoryLineBytes) + string(line) + "\n" + string(line) + "\n"
	if err := os.WriteFile(path, []byte(history), 0o600); err != nil {
		t.Fatal(err)
	}
	if report, err := LoadReport("", true); err != nil || report.Summary.TotalSaved != 43 {
		t.Errorf("before compaction: saved %d, err %v", report.Summary.TotalSaved, err)
	}
	if err := RecordRun(record); err != nil {
		t.Fatal(err)
	}
	if report, err := LoadReport("", true); err != nil || report.Summary.TotalSaved != 86 {
		t.Errorf("after compaction: saved %d, err %v", report.Summary.TotalSaved, err)
	}
}

func TestRecordRunRejectsOversizedEncodedLine(t *testing.T) {
	setTrackingEnv(t)
	record := Record{Timestamp: time.Now(), Command: "gradle test"}
	if err := RecordRun(record); err != nil {
		t.Fatal(err)
	}
	record.RawLogPath = strings.Repeat("\\", 1<<19)
	if err := RecordRun(record); err == nil {
		t.Fatal("accepted a line larger than the write limit after JSON escaping")
	}
	if report, err := LoadReport("", true); err != nil || report.Summary.TotalCommands != 1 {
		t.Errorf("saved history changed: count %d, err %v", report.Summary.TotalCommands, err)
	}
}

func seedFullHistoryLine(t *testing.T, limit int) (string, Record) {
	t.Helper()
	setTrackingEnv(t)
	path, err := dbPath()
	if err != nil {
		t.Fatal(err)
	}
	record := Record{Timestamp: time.Now(), Command: "gradle test", ProjectPath: "x"}
	line, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	// The stored line fits exactly. Adding the tracking version would overflow it.
	record.ProjectPath = strings.Repeat("x", limit-len(line))
	if err := writeRecords(path, []Record{record}); err != nil {
		t.Fatal(err)
	}
	return path, record
}

func TestRecordRunMigratesFullSizeLegacyLine(t *testing.T) {
	path, record := seedFullHistoryLine(t, maxNewRecordBytes)
	for range 2 {
		if err := RecordRun(Record{Timestamp: time.Now(), Command: "gradle check", SavedTokens: 10}); err != nil {
			t.Fatal(err)
		}
	}
	saved, err := loadRecords(path)
	if err != nil || len(saved) != 3 || saved[0].Command != "v2:gradle test" || saved[0].ProjectPath != record.ProjectPath {
		t.Fatalf("failed to retain and sanitize a full legacy line: count %d, err %v", len(saved), err)
	}
	report, err := LoadReport("", true)
	if err != nil || report.Summary.TotalCommands != 3 || report.Summary.TotalSaved != 20 {
		t.Fatalf("LoadReport after full legacy migration: summary=%+v err=%v", report.Summary, err)
	}
}

func TestRecordRunMigratesEscapingFullSizeLegacyLine(t *testing.T) {
	setTrackingEnv(t)
	path, err := dbPath()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	rawProject := strings.Repeat("<", 400*1024)
	// Hand-encoded legacy JSON with raw '<' (< 1 MiB on disk) expands to ~2.4 MiB when JSON-escaped.
	legacyLine := fmt.Sprintf(`{"timestamp":%q,"project_path":%q,"command":"gradle test","mode":"human","success":true,"raw_tokens":100,"emitted_tokens":10,"saved_tokens":90,"savings_pct":90}`, now.Format(time.RFC3339Nano), rawProject) + "\n"
	if len(legacyLine) > maxNewRecordBytes {
		t.Fatalf("legacy fixture unexpectedly exceeded 1 MiB: %d", len(legacyLine))
	}
	if err := os.WriteFile(path, []byte(legacyLine), 0o600); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		if err := RecordRun(Record{Timestamp: now.Add(time.Minute), Command: "gradle check", Mode: "human", Success: true, RawTokens: 50, EmittedTokens: 5, SavedTokens: 45, SavingsPct: 90}); err != nil {
			t.Fatalf("RecordRun with escaping legacy line failed: %v", err)
		}
	}
	saved, err := loadRecords(path)
	if err != nil || len(saved) != 3 || saved[0].Command != "v2:gradle test" || saved[0].ProjectPath != rawProject {
		t.Fatalf("failed to retain escaped migrated record: count=%d err=%v", len(saved), err)
	}
	report, err := LoadReport("", true)
	if err != nil || report.Summary.TotalCommands != 3 || report.Summary.TotalSaved != 180 {
		t.Fatalf("LoadReport after escaped migration: summary=%+v err=%v", report.Summary, err)
	}
}

func TestPreMigrationPropertySizes(t *testing.T) {
	for command, original := range map[string]string{
		"-P<redacted> -D<redacted>":                          "-Px -Dx",
		"--project-prop=<redacted> --system-prop=<redacted>": "--project-prop= --system-prop=",
		"-P <redacted> --system-prop <redacted>":             "-P x --system-prop x",
		"--tests <redacted>":                                 "--tests <redacted>",
	} {
		if got := minPreMigrationPayloadBytes(Record{Command: "v2:" + command}); got != len(original) {
			t.Errorf("minimum size for %q = %d, want %d", command, got, len(original))
		}
	}
}

func TestHistorySkipsUntrustedOversizedLegacyLines(t *testing.T) {
	setTrackingEnv(t)
	path, err := dbPath()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)

	valid := Record{Timestamp: now, ProjectPath: "/tmp/p", Command: "gradle test", Mode: "human", Success: true, RawTokens: 100, EmittedTokens: 10, SavedTokens: 90, SavingsPct: 90}
	validJSON, err := json.Marshal(valid)
	if err != nil {
		t.Fatal(err)
	}

	// 1. 2 MiB unmigrated legacy line.
	unmigrated2MiB, err := json.Marshal(Record{Timestamp: now, ProjectPath: strings.Repeat("a", 2<<20), Command: "gradle -Psecret=1", Mode: "human", Success: true, SavedTokens: 1000})
	if err != nil {
		t.Fatal(err)
	}
	// 2. 2 MiB line of raw '<' that would expand to ~12 MiB (> 8 MiB) if migrated.
	expanding2MiB := fmt.Sprintf(`{"timestamp":%q,"project_path":"%s","command":"gradle test","mode":"human","success":true,"saved_tokens":2000}`, now.Format(time.RFC3339Nano), strings.Repeat("<", 2<<20))
	// 3. 2 MiB forged sanitized-looking line with canonical layout but impossible decoded size.
	forged2MiB, err := json.Marshal(Record{Timestamp: now, ProjectPath: strings.Repeat("b", 2<<20), Command: "v2:gradle test", Mode: "human", Success: true, SavedTokens: 3000})
	if err != nil {
		t.Fatal(err)
	}
	// 4. Unmigrated line 1 byte past the 1 MiB exact boundary.
	over1MiBRec := Record{Timestamp: now, Command: "gradle test", ProjectPath: "x", SavedTokens: 4000}
	over1MiBBase, err := json.Marshal(over1MiBRec)
	if err != nil {
		t.Fatal(err)
	}
	over1MiBRec.ProjectPath = strings.Repeat("x", maxNewRecordBytes-len(over1MiBBase)+1)
	over1MiB, err := json.Marshal(over1MiBRec)
	if err != nil {
		t.Fatal(err)
	}
	if len(over1MiB)+1 != maxNewRecordBytes+1 {
		t.Fatalf("expected 1 MiB + 1 line, got %d", len(over1MiB)+1)
	}

	escaped, err := json.Marshal(Record{Timestamp: now, ProjectPath: strings.Repeat("\t", 600*1024), Command: "v2:gradle test"})
	if err != nil {
		t.Fatal(err)
	}
	// A test filter containing literal markers could not have grown through redaction.
	filter := strings.Repeat("x<redacted>", maxNewRecordBytes/len("x<redacted>")+1)
	literal, err := json.Marshal(Record{Timestamp: now, Command: "v2:gradle --tests " + filter})
	if err != nil {
		t.Fatal(err)
	}
	content := strings.Join([]string{
		string(literal),
		string(escaped),
		string(unmigrated2MiB),
		expanding2MiB,
		string(forged2MiB),
		string(over1MiB),
		string(validJSON),
	}, "\n") + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	// Before compaction: untrusted oversized lines must be ignored by both readers.
	if report, err := LoadReport("", true); err != nil || report.Summary.TotalCommands != 1 || report.Summary.TotalSaved != 90 {
		t.Fatalf("LoadReport before compaction included oversized lines: summary=%+v err=%v", report.Summary, err)
	}
	if recs, err := loadRecords(path); err != nil || len(recs) != 1 {
		t.Fatalf("loadRecords before compaction: count=%d err=%v", len(recs), err)
	}

	// Normal and subsequent writes must succeed and scrub oversized untrusted lines.
	for i := range 2 {
		if err := RecordRun(Record{Timestamp: now.Add(time.Duration(i+1) * time.Minute), ProjectPath: "/tmp/p", Command: "gradle check", Mode: "human", Success: true, RawTokens: 50, EmittedTokens: 5, SavedTokens: 45, SavingsPct: 90}); err != nil {
			t.Fatalf("RecordRun #%d blocked by untrusted oversized line: %v", i+1, err)
		}
	}
	if report, err := LoadReport("", true); err != nil || report.Summary.TotalCommands != 3 || report.Summary.TotalSaved != 180 {
		t.Fatalf("LoadReport after compaction: summary=%+v err=%v", report.Summary, err)
	}
	rawAfter, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawAfter), "secret=1") {
		t.Fatalf("untrusted oversized line secret survived compaction")
	}
	if strings.Contains(string(rawAfter), string(literal)) {
		t.Fatal("oversized literal filter survived compaction")
	}
}

func TestRecordRunPreservesHistoryWhenMigrationExceedsLimit(t *testing.T) {
	path, record := seedFullHistoryLine(t, maxNewRecordBytes)
	prevLimit := maxMigratedRecordBytes
	maxMigratedRecordBytes = maxNewRecordBytes
	t.Cleanup(func() { maxMigratedRecordBytes = prevLimit })

	if err := RecordRun(Record{Timestamp: time.Now(), Command: "gradle check"}); err == nil {
		t.Error("expected compaction to reject the expanded record")
	}
	saved, err := loadRecords(path)
	if err != nil || len(saved) != 1 || saved[0].Command != record.Command || saved[0].ProjectPath != record.ProjectPath {
		t.Fatalf("lost the original record during migration: count %d, err %v", len(saved), err)
	}
}

func TestRecordRunConcurrentAndPermissions(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, ".config"))
	t.Setenv("APPDATA", dir)

	now := time.Now().UTC().Truncate(time.Second)
	if err := RecordRun(Record{
		Timestamp:     now,
		ProjectPath:   "/tmp/proj",
		Command:       "gradle test",
		Mode:          "human",
		Success:       true,
		RawTokens:     1000,
		EmittedTokens: 100,
		SavedTokens:   900,
		SavingsPct:    90.0,
	}); err != nil {
		t.Fatal(err)
	}

	path, err := dbPath()
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			errs <- RecordRun(Record{
				Timestamp:     now.Add(time.Duration(1+id) * time.Minute),
				ProjectPath:   "/tmp/proj",
				Command:       fmt.Sprintf("gradle task%02d", id),
				Mode:          "human",
				Success:       true,
				RawTokens:     400 + id*10,
				EmittedTokens: 40,
				SavedTokens:   360 + id*10,
				SavingsPct:    90.0,
			})
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent RecordRun failed: %v", err)
		}
	}

	if runtime.GOOS != "windows" {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm()&0o077 != 0 {
			t.Fatalf("expected private tracking file permissions, got %o", info.Mode().Perm())
		}
	}

	report, err := LoadReport("", true)
	if err != nil {
		t.Fatal(err)
	}
	if report.Summary.TotalCommands != 9 {
		t.Fatalf("expected 9 total commands, got %d", report.Summary.TotalCommands)
	}
}

func TestExpandedHistoryRetainsQuotedTestFilter(t *testing.T) {
	checkExpandedHistory(t, `gradle test --tests "Some-Demo  Test"`, "gradle test --tests Some-Demo Test")
	for _, command := range []string{`gradle --tests 'Some  Test'`, `gradle --tests "Some'  Test"`} {
		t.Run(command, func(t *testing.T) {
			checkExpandedHistory(t, command, "gradle --tests Some Test")
		})
	}
}

func TestExpandedHistoryAcceptsEmptyPropertyValues(t *testing.T) {
	for _, flag := range []string{"--project-prop=", "--system-prop="} {
		t.Run(flag, func(t *testing.T) {
			args := make([]string, 256)
			for i := range args {
				args[i] = flag
			}
			command := gradle.Command{Executable: "gradle", Args: args}
			want := "gradle" + strings.Repeat(" "+flag+"<redacted>", 256)
			checkExpandedHistory(t, command.TrackingLine(), want)
			checkExpandedHistory(t, "v2:gradle"+strings.Repeat(" "+flag, 256), "<redacted legacy command>")
		})
	}
}

func TestExpandedHistoryKeepsMalformedUTF8(t *testing.T) {
	invalid := strings.Repeat("\xff", 128)
	checkExpandedHistory(t, `gradle --tests "Some'  Test`+invalid+`"`, "gradle --tests Some Test"+strings.Repeat("\uFFFD", 128))
}

func TestExpandedHistoryRedactsAmbiguousProperties(t *testing.T) {
	for _, command := range []string{
		`gradle --tests "Some'  Test -Ppassword=privateWord extraWord"`,
		"v2:gradle -Ppassword=privateWord extraWord",
		"v2:gradle --system-prop password=privateWord extraWord",
		"v2:gradle --project-prop= privateWord extraWord",
		"v2:gradle --system-prop= privateWord extraWord",
		`v2:gradle --tests "Some Test --project-prop= privateWord extraWord"`,
		`v2:gradle --tests "Some Test --system-prop= privateWord extraWord"`,
	} {
		t.Run(command, func(t *testing.T) {
			checkExpandedHistory(t, command, "<redacted legacy command>")
		})
	}
}

func checkExpandedHistory(t *testing.T, command, want string) {
	t.Helper()
	setTrackingEnv(t)
	path, err := dbPath()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	prefix := fmt.Sprintf(`{"timestamp":%q,"command":%q,"saved_tokens":33,"project_path":"<`, now.Format(time.RFC3339Nano), command)
	prefix = strings.ReplaceAll(prefix, `\xff`, "\xff")
	const suffix = `"}` + "\n"
	// Fill the legacy line to the exact limit before sanitization and JSON escaping.
	line := prefix + strings.Repeat("x", maxNewRecordBytes-len(prefix)-len(suffix)) + suffix
	if err := os.WriteFile(path, []byte(line), 0600); err != nil {
		t.Fatal(err)
	}
	if want == "<redacted legacy command>" {
		original, err := LoadReport("", true)
		if err != nil || len(original.Recent) != 1 || original.Recent[0].Command != want {
			t.Errorf("ambiguous label visible in original report")
		}
	}
	for i := range 2 {
		if err := RecordRun(Record{Timestamp: now, Command: "gradle check"}); err != nil {
			t.Fatal(err)
		}
		report, err := LoadReport("", false)
		if err != nil || report.Summary.TotalCommands != i+2 || report.Summary.TotalSaved != 33 {
			t.Fatalf("legacy row lost after write %d: %+v, %v", i+1, report.Summary, err)
		}
		if want == "<redacted legacy command>" {
			raw, err := os.ReadFile(path)
			if err != nil || strings.Contains(string(raw), "privateWord") || strings.Contains(string(raw), "extraWord") {
				t.Errorf("property text retained after write %d", i+1)
			}
		}
		buckets := report.Summary.ByCommand
		if len(buckets) != 2 || buckets[0].Command != want || buckets[0].SavedTokens != 33 {
			t.Fatalf("incorrect command attribution after write %d: %+v", i+1, buckets)
		}
	}
}

func TestReportKeepsCommandAfterScannerRefill(t *testing.T) {
	setTrackingEnv(t)
	path, err := dbPath()
	if err != nil {
		t.Fatal(err)
	}
	first := `{"command":"v2:gradle","saved_tokens":1}` + "\n"
	rest := `{"command":"v2:second","saved_tokens":0}` + "\n"
	data := first + strings.Repeat(rest, 4096)
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	report, err := LoadReport("", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Summary.ByCommand) != 2 || report.Summary.ByCommand[0].Command != "gradle" || len(report.Recent) == 0 || report.Recent[0].Command != "gradle" {
		t.Fatalf("first command lost after refill: %+v", report.Summary.ByCommand)
	}
}
