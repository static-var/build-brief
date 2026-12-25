package tracking

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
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

func TestRecordRunSteadyStateAppendAndFallbacks(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, ".config"))
	t.Setenv("APPDATA", dir)

	now := time.Now().UTC().Truncate(time.Second)
	for i := 0; i < 3; i++ {
		if err := RecordRun(Record{
			Timestamp:     now.Add(time.Duration(i) * time.Minute),
			ProjectPath:   "/tmp/proj",
			Command:       "gradle test",
			Mode:          "human",
			Success:       true,
			RawTokens:     1000,
			EmittedTokens: 100,
			SavedTokens:   900,
			SavingsPct:    90.0,
		}); err != nil {
			t.Fatalf("RecordRun(%d): %v", i, err)
		}
	}

	path, err := dbPath()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(trackingStatePath(path)); err != nil {
		t.Fatalf("expected state file after steady-state append: %v", err)
	}

	// Relaxed permissions must force compaction back to 0600 on Unix.
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := RecordRun(Record{
			Timestamp:     now.Add(5 * time.Minute),
			ProjectPath:   "/tmp/proj",
			Command:       "gradle check",
			Mode:          "human",
			Success:       true,
			RawTokens:     500,
			EmittedTokens: 50,
			SavedTokens:   450,
			SavingsPct:    90.0,
		}); err != nil {
			t.Fatalf("RecordRun permission repair: %v", err)
		}
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm()&0o077 != 0 {
			t.Fatalf("expected private tracking file permissions, got %o", info.Mode().Perm())
		}
	}

	// Concurrent steady-state appends must not lose any records.
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			errs <- RecordRun(Record{
				Timestamp:     now.Add(time.Duration(10+id) * time.Minute),
				ProjectPath:   "/tmp/proj",
				Command:       "gradle assemble",
				Mode:          "human",
				Success:       true,
				RawTokens:     400,
				EmittedTokens: 40,
				SavedTokens:   360,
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

	report, err := LoadReport("", true)
	if err != nil {
		t.Fatal(err)
	}
	wantTotal := 11
	if runtime.GOOS != "windows" {
		wantTotal = 12
	}
	if report.Summary.TotalCommands != wantTotal {
		t.Fatalf("expected %d total commands, got %d", wantTotal, report.Summary.TotalCommands)
	}

	if err := Reset(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(trackingStatePath(path)); !os.IsNotExist(err) {
		t.Fatalf("expected Reset to remove state sidecar, got err=%v", err)
	}
}
