package tracking

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestEstimateReaderTokensMatchesString(t *testing.T) {
	text := strings.Repeat("gradle output line with unicode π\n", 2048)

	got, err := EstimateReaderTokens(strings.NewReader(text))
	if err != nil {
		t.Fatalf("estimate reader tokens: %v", err)
	}

	want := EstimateTokens(text)
	if got != want {
		t.Fatalf("expected %d tokens, got %d", want, got)
	}
}

func TestEstimateFileTokensMatchesString(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "gradle.log")
	text := strings.Repeat("BUILD SUCCESSFUL\n", 4096)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatalf("write log: %v", err)
	}

	got, err := EstimateFileTokens(path)
	if err != nil {
		t.Fatalf("estimate file tokens: %v", err)
	}

	want := EstimateTokens(text)
	if got != want {
		t.Fatalf("expected %d tokens, got %d", want, got)
	}
}

func TestRecordRunDropsExpiredRecords(t *testing.T) {
	setTrackingEnv(t)

	path, err := dbPath()
	if err != nil {
		t.Fatalf("db path: %v", err)
	}

	expired := Record{
		Timestamp:     time.Now().AddDate(0, 0, -retentionDays-1),
		ProjectPath:   "/tmp/project",
		Command:       "gradlew oldTask",
		RawTokens:     100,
		EmittedTokens: 25,
		SavedTokens:   75,
		SavingsPct:    75,
	}
	if err := writeRecords(path, []Record{expired}); err != nil {
		t.Fatalf("seed records: %v", err)
	}

	current := Record{
		Timestamp:     time.Now(),
		ProjectPath:   "/tmp/project",
		Command:       "gradlew test",
		RawTokens:     200,
		EmittedTokens: 50,
		SavedTokens:   150,
		SavingsPct:    75,
		ExecTimeMs:    1234,
	}
	if err := RecordRun(current); err != nil {
		t.Fatalf("record run: %v", err)
	}

	report, err := LoadReport("", true)
	if err != nil {
		t.Fatalf("load report: %v", err)
	}
	if report.Summary.TotalCommands != 1 {
		t.Fatalf("expected 1 retained command, got %d", report.Summary.TotalCommands)
	}
	if len(report.Recent) != 1 || report.Recent[0].Command != current.Command {
		t.Fatalf("unexpected recent records: %+v", report.Recent)
	}
}

func TestTrackingEnvironmentUsesTestAppDataOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("os.UserConfigDir uses AppData only on Windows")
	}

	configDir := setTrackingEnv(t)
	path, err := dbPath()
	if err != nil {
		t.Fatalf("db path: %v", err)
	}
	if filepath.Dir(path) != filepath.Join(configDir, "build-brief") {
		t.Fatalf("expected isolated tracking path under %q, got %q", configDir, path)
	}
}

func TestRecordRunConcurrentPreservesAllRecords(t *testing.T) {
	setTrackingEnv(t)

	const runs = 12
	start := make(chan struct{})
	errCh := make(chan error, runs)
	var wg sync.WaitGroup

	for i := 0; i < runs; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			errCh <- RecordRun(Record{
				Timestamp:     time.Now().Add(time.Duration(i) * time.Millisecond),
				ProjectPath:   "/tmp/project",
				Command:       fmt.Sprintf("gradlew task-%d", i),
				RawTokens:     100 + i,
				EmittedTokens: 25,
				SavedTokens:   75 + i,
				SavingsPct:    75,
				ExecTimeMs:    int64(1000 + i),
			})
		}(i)
	}

	close(start)
	wg.Wait()
	close(errCh)

	for err := range errCh {
		if err != nil {
			t.Fatalf("concurrent record run failed: %v", err)
		}
	}

	report, err := LoadReport("", true)
	if err != nil {
		t.Fatalf("load report: %v", err)
	}
	if report.Summary.TotalCommands != runs {
		t.Fatalf("expected %d commands, got %d", runs, report.Summary.TotalCommands)
	}
}

func TestResetRemovesTrackingData(t *testing.T) {
	setTrackingEnv(t)

	if err := RecordRun(Record{
		Timestamp:     time.Now(),
		ProjectPath:   "/tmp/project",
		Command:       "gradlew test",
		RawTokens:     120,
		EmittedTokens: 30,
		SavedTokens:   90,
		SavingsPct:    75,
	}); err != nil {
		t.Fatalf("record run: %v", err)
	}

	if err := Reset(); err != nil {
		t.Fatalf("reset: %v", err)
	}

	report, err := LoadReport("", true)
	if err != nil {
		t.Fatalf("load report after reset: %v", err)
	}
	if report.Summary.TotalCommands != 0 {
		t.Fatalf("expected empty report after reset, got %+v", report.Summary)
	}
}

func TestAcquireLockFileBreaksStaleLock(t *testing.T) {
	setTrackingEnv(t)

	lockPath := filepath.Join(t.TempDir(), "tracking.jsonl.lock")
	stale := fmt.Sprintf("pid=%d\ncreated_at=%s\n", 999999, time.Now().Add(-staleLockAge-time.Second).UTC().Format(time.RFC3339Nano))
	if err := os.WriteFile(lockPath, []byte(stale), 0o600); err != nil {
		t.Fatalf("write stale lock: %v", err)
	}

	lockFile, err := acquireLockFile(lockPath, time.Second)
	if err != nil {
		t.Fatalf("acquire lock after stale lock: %v", err)
	}
	releaseLockFile(lockPath, lockFile)
}

func TestAcquireLockFileReleaseAllowsNextContender(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "tracking.jsonl.lock")
	first, err := acquireLockFile(lockPath, time.Second)
	if err != nil {
		t.Fatalf("acquire first lock: %v", err)
	}
	if err := releaseLockFile(lockPath, first); err != nil {
		t.Fatalf("release first lock: %v", err)
	}

	second, err := acquireLockFile(lockPath, time.Second)
	if err != nil {
		t.Fatalf("acquire lock after release: %v", err)
	}
	if err := releaseLockFile(lockPath, second); err != nil {
		t.Fatalf("release second lock: %v", err)
	}
}

func TestReleaseDoesNotRemoveReclaimedSuccessorLock(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "tracking.jsonl.lock")
	original, err := acquireLockFile(lockPath, time.Second)
	if err != nil {
		t.Fatalf("acquire original lock: %v", err)
	}
	if original.token == "" {
		t.Fatal("original lock has no ownership token")
	}

	// The old process and its lock handle have ended, but its token callback is
	// delayed. Stale reclamation, rather than this test, must create the successor.
	if err := original.file.Close(); err != nil {
		t.Fatalf("close original owner handle: %v", err)
	}
	stale := fmt.Sprintf("pid=%d\ncreated_at=%s\ntoken=%s\n", 999999, time.Now().Add(-staleLockAge-time.Second).UTC().Format(time.RFC3339Nano), original.token)
	if err := os.WriteFile(lockPath, []byte(stale), 0o600); err != nil {
		t.Fatalf("write stale original lock: %v", err)
	}

	successor, err := acquireLockFile(lockPath, time.Second)
	if err != nil {
		t.Fatalf("reclaim and acquire successor lock: %v", err)
	}
	t.Cleanup(func() {
		if err := releaseLockFile(lockPath, successor); err != nil {
			t.Errorf("release successor lock: %v", err)
		}
	})
	metadata, err := readLockMetadata(lockPath)
	if err != nil {
		t.Fatalf("read successor metadata: %v", err)
	}
	if metadata.Token != successor.token || successor.token == original.token {
		t.Fatalf("unexpected ownership tokens: original=%q successor=%q metadata=%q", original.token, successor.token, metadata.Token)
	}

	if err := releaseLockOwnership(lockPath, original.token); err != nil {
		t.Fatalf("release delayed original token: %v", err)
	}
	if _, err := os.Stat(lockPath); err != nil {
		t.Fatalf("original release removed successor lock: %v", err)
	}

	third, err := acquireLockFile(lockPath, 100*time.Millisecond)
	if err == nil {
		if releaseErr := releaseLockFile(lockPath, third); releaseErr != nil {
			t.Errorf("release third lock: %v", releaseErr)
		}
		t.Fatal("third contender acquired successor lock")
	}
}

func TestReadLockMetadataRejectsUntrustedStructure(t *testing.T) {
	validCreatedAt := time.Now().UTC().Format(time.RFC3339Nano)
	for _, test := range []struct {
		name     string
		contents string
	}{
		{name: "truncated", contents: "pid=1"},
		{name: "malformed line", contents: "pid=1\ncreated_at=" + validCreatedAt + "\nnot-a-field\n"},
		{name: "duplicate known field", contents: "pid=1\npid=2\n"},
		{name: "unknown field", contents: "pid=1\nowner=someone\n"},
		{name: "too many lines", contents: "pid=1\ncreated_at=" + validCreatedAt + "\ntoken=" + strings.Repeat("a", 32) + "\nprocess_identity=v1:anything\nowner=someone\n"},
		{name: "oversized field", contents: strings.Repeat("p", maxLockMetadataField+1) + "=1\n"},
		{name: "oversized value", contents: "pid=1\ntoken=" + strings.Repeat("a", maxLockMetadataValue+1) + "\n"},
		{name: "oversized file", contents: "pid=1\n" + strings.Repeat("x", maxLockMetadataBytes) + "\n"},
		{name: "invalid pid", contents: "pid=+1\n"},
		{name: "invalid timestamp", contents: "pid=1\ncreated_at=not-a-time\n"},
		{name: "arbitrary v1 identity", contents: "pid=1\nprocess_identity=v1:anything\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "tracking.jsonl.lock")
			if err := os.WriteFile(path, []byte(test.contents), 0o600); err != nil {
				t.Fatalf("write lock: %v", err)
			}
			if _, err := readLockMetadata(path); err == nil {
				t.Fatal("accepted untrusted lock metadata")
			}
		})
	}
}

func TestShouldBreakStaleLockFailsClosedForMalformedLiveOwner(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "tracking.jsonl.lock")
	metadata := fmt.Sprintf("pid=%d\ncreated_at=%s\nunknown=field\n", os.Getpid(), time.Now().Add(-staleLockAge-time.Second).UTC().Format(time.RFC3339Nano))
	if err := os.WriteFile(lockPath, []byte(metadata), 0o600); err != nil {
		t.Fatalf("write malformed lock: %v", err)
	}

	if shouldBreakStaleLock(lockPath) {
		t.Fatal("reclaimed malformed lock without independently proving owner death")
	}
}

func TestMalformedMetadataReclaimsOnlyWhenIndependentEvidenceProvesStale(t *testing.T) {
	deadPID := 999999
	if known, alive := processLiveness(deadPID); !known || alive {
		t.Skipf("cannot establish that PID %d is dead", deadPID)
	}
	for _, test := range []struct {
		name     string
		metadata string
		want     bool
	}{
		{
			name:     "dead pid despite unknown field",
			metadata: fmt.Sprintf("pid=%d\nunknown=field\n", deadPID),
			want:     true,
		},
		{
			name:     "live pid despite duplicate field",
			metadata: fmt.Sprintf("pid=%d\npid=%d\n", os.Getpid(), deadPID),
			want:     false,
		},
		{
			name:     "exact identity mismatch despite unknown field",
			metadata: fmt.Sprintf("pid=%d\nprocess_identity=%s\nunknown=field\n", os.Getpid(), testProcessIdentity(t, "original")),
			want:     true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "tracking.jsonl.lock")
			if err := os.WriteFile(path, []byte(test.metadata), 0o600); err != nil {
				t.Fatalf("write lock: %v", err)
			}
			withProcessIdentityForPID(t, func(int) (string, bool) { return testProcessIdentity(t, "replacement"), true })
			if got := shouldBreakStaleLock(path); got != test.want {
				t.Fatalf("shouldBreakStaleLock() = %v, want %v", got, test.want)
			}
		})
	}
}

func TestWriteLockMetadataPersistsProcessIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tracking.jsonl.lock")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatalf("create lock: %v", err)
	}
	defer file.Close()
	identity := testProcessIdentity(t, "current")
	withProcessIdentityForPID(t, func(int) (string, bool) { return identity, true })

	if err := writeLockMetadata(&lockHandle{file: file, token: newLockToken()}); err != nil {
		t.Fatalf("write metadata: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("close lock: %v", err)
	}
	metadata, err := readLockMetadata(path)
	if err != nil {
		t.Fatalf("read metadata: %v", err)
	}
	if metadata.ProcessIdentity != identity {
		t.Fatalf("expected persisted process identity, got %q", metadata.ProcessIdentity)
	}
}

func TestShouldBreakStaleLockReclaimsSamePIDWithWrongProcessIdentity(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "tracking.jsonl.lock")
	original := testProcessIdentity(t, "original")
	replacement := testProcessIdentity(t, "replacement")
	metadata := fmt.Sprintf("pid=%d\ncreated_at=%s\nprocess_identity=%s\n", os.Getpid(), time.Now().Add(-staleLockAge-time.Second).UTC().Format(time.RFC3339Nano), original)
	if err := os.WriteFile(lockPath, []byte(metadata), 0o600); err != nil {
		t.Fatalf("write stale reused-pid lock: %v", err)
	}
	withProcessIdentityForPID(t, func(int) (string, bool) { return replacement, true })

	if !shouldBreakStaleLock(lockPath) {
		t.Fatal("did not reclaim stale lock owned by a prior process with the same PID")
	}
}

func TestShouldBreakStaleLockRetainsSamePIDWithMatchingProcessIdentity(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "tracking.jsonl.lock")
	original := testProcessIdentity(t, "original")
	metadata := fmt.Sprintf("pid=%d\ncreated_at=%s\nprocess_identity=%s\n", os.Getpid(), time.Now().Add(-staleLockAge-time.Second).UTC().Format(time.RFC3339Nano), original)
	if err := os.WriteFile(lockPath, []byte(metadata), 0o600); err != nil {
		t.Fatalf("write live-owner lock: %v", err)
	}
	withProcessIdentityForPID(t, func(int) (string, bool) { return original, true })

	if shouldBreakStaleLock(lockPath) {
		t.Fatal("reclaimed a lock owned by the original live process")
	}
}

func TestShouldBreakStaleLockRetainsLiveLegacyOwner(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "tracking.jsonl.lock")
	metadata := fmt.Sprintf("pid=%d\ncreated_at=%s\n", os.Getpid(), time.Now().Add(-staleLockAge-time.Second).UTC().Format(time.RFC3339Nano))
	if err := os.WriteFile(lockPath, []byte(metadata), 0o600); err != nil {
		t.Fatalf("write legacy live-owner lock: %v", err)
	}

	if shouldBreakStaleLock(lockPath) {
		t.Fatal("reclaimed a live legacy lock")
	}
}

func TestShouldBreakStaleLockRetainsLiveOwnerWhenIdentityIsMalformedOrUnavailable(t *testing.T) {
	for _, test := range []struct {
		name     string
		identity string
		lookup   func(int) (string, bool)
	}{
		{
			name:     "malformed metadata identity",
			identity: "not-a-process-identity",
			lookup:   func(int) (string, bool) { return "v1:test:current", true },
		},
		{
			name:     "identity lookup unavailable",
			identity: testProcessIdentity(t, "original"),
			lookup:   func(int) (string, bool) { return "", false },
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			lockPath := filepath.Join(t.TempDir(), "tracking.jsonl.lock")
			metadata := fmt.Sprintf("pid=%d\ncreated_at=%s\nprocess_identity=%s\n", os.Getpid(), time.Now().Add(-staleLockAge-time.Second).UTC().Format(time.RFC3339Nano), test.identity)
			if err := os.WriteFile(lockPath, []byte(metadata), 0o600); err != nil {
				t.Fatalf("write lock: %v", err)
			}
			withProcessIdentityForPID(t, test.lookup)

			if shouldBreakStaleLock(lockPath) {
				t.Fatal("reclaimed a live lock without a trustworthy process identity")
			}
		})
	}
}

func TestValidProcessIdentityRequiresExactCurrentPlatformGrammar(t *testing.T) {
	valid := testProcessIdentity(t, "current")
	invalid := []string{
		"v1:anything",
		"v1:linux:550e8400-e29b-41d4-a716-446655440000:0",
		"v1:linux:550E8400-e29b-41d4-a716-446655440000:1",
		"v1:darwin:1:1000000",
		"v1:windows:0",
		"v1:" + runtime.GOOS + ":not-a-number",
	}
	if !validProcessIdentity(valid) {
		t.Fatalf("rejected valid current-platform identity %q", valid)
	}
	for _, identity := range invalid {
		if validProcessIdentity(identity) {
			t.Fatalf("accepted malformed or wrong-platform identity %q", identity)
		}
	}
}

func testProcessIdentity(t *testing.T, variant string) string {
	t.Helper()
	values := map[string]string{"original": "1", "replacement": "2", "current": "3"}
	value := values[variant]
	switch runtime.GOOS {
	case "linux":
		return "v1:linux:550e8400-e29b-41d4-a716-446655440000:" + value
	case "darwin":
		return "v1:darwin:1:" + value
	case "windows":
		return "v1:windows:" + value
	default:
		t.Skip("this platform has no supported process identity grammar")
		return ""
	}
}

func withProcessIdentityForPID(t *testing.T, lookup func(int) (string, bool)) {
	t.Helper()
	original := processIdentityForPID
	processIdentityForPID = lookup
	t.Cleanup(func() { processIdentityForPID = original })
}

func TestAcquireLockFileDoesNotReclaimLiveOwnerOverAge(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "tracking.jsonl.lock")
	metadata := fmt.Sprintf("pid=%d\ncreated_at=%s\n", os.Getpid(), time.Now().Add(-staleLockAge-time.Second).UTC().Format(time.RFC3339Nano))
	if err := os.WriteFile(lockPath, []byte(metadata), 0o600); err != nil {
		t.Fatalf("write old live-owner lock: %v", err)
	}

	lockFile, err := acquireLockFile(lockPath, 100*time.Millisecond)
	if err == nil {
		releaseLockFile(lockPath, lockFile)
		t.Fatal("acquired lock held by a live owner older than stale age")
	}
	if _, err := os.Stat(lockPath); err != nil {
		t.Fatalf("live-owner lock was reclaimed: %v", err)
	}
}

func TestDelayedStaleObserverCannotRemoveSuccessorLock(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "tracking.jsonl.lock")
	stale := fmt.Sprintf("pid=%d\ncreated_at=%s\n", 999999, time.Now().Add(-staleLockAge-time.Second).UTC().Format(time.RFC3339Nano))
	if err := os.WriteFile(lockPath, []byte(stale), 0o600); err != nil {
		t.Fatalf("write stale lock: %v", err)
	}

	observed := make(chan struct{})
	resume := make(chan struct{})
	result := make(chan struct {
		reclaimed bool
		err       error
	}, 1)
	go func() {
		if !shouldBreakStaleLock(lockPath) {
			result <- struct {
				reclaimed bool
				err       error
			}{err: fmt.Errorf("observer did not see stale lock")}
			return
		}
		close(observed)
		<-resume
		reclaimed, err := reclaimStaleLock(lockPath, time.Second)
		result <- struct {
			reclaimed bool
			err       error
		}{reclaimed, err}
	}()
	<-observed

	successor, err := acquireLockFile(lockPath, time.Second)
	if err != nil {
		t.Fatalf("acquire successor lock: %v", err)
	}
	defer releaseLockFile(lockPath, successor)
	close(resume)

	got := <-result
	if got.err != nil {
		t.Fatalf("delayed stale reclamation: %v", got.err)
	}
	if got.reclaimed {
		t.Fatal("delayed stale observer reclaimed a successor lock")
	}
	if _, err := os.Stat(lockPath); err != nil {
		t.Fatalf("successor lock was removed: %v", err)
	}
}

func TestRemoveLockFileRetriesContendedRemoval(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "tracking.jsonl.lock")
	if err := os.WriteFile(lockPath, []byte("lock"), 0o600); err != nil {
		t.Fatalf("write lock: %v", err)
	}

	attempts := 0
	err := removeLockFile(lockPath, time.Second, func(path string) error {
		attempts++
		if attempts < 3 {
			return os.ErrPermission
		}
		return os.Remove(path)
	})
	if err != nil {
		t.Fatalf("remove contended lock: %v", err)
	}
	if attempts != 3 {
		t.Fatalf("expected three removal attempts, got %d", attempts)
	}
	if _, err := os.Stat(lockPath); !os.IsNotExist(err) {
		t.Fatalf("expected lock to be removed, stat error: %v", err)
	}
}

func TestWriteRecordsFailuresCleanOwnedTempAndPreserveHistory(t *testing.T) {
	for _, test := range []struct {
		name string
		fail func(t *testing.T)
	}{
		{
			name: "write",
			fail: func(t *testing.T) {
				original := encodeTrackingRecord
				encodeTrackingRecord = func(*json.Encoder, Record) error { return fmt.Errorf("write failed") }
				t.Cleanup(func() { encodeTrackingRecord = original })
			},
		},
		{
			name: "rename",
			fail: func(t *testing.T) {
				original := renameTrackingFile
				renameTrackingFile = func(string, string) error { return fmt.Errorf("rename failed") }
				t.Cleanup(func() { renameTrackingFile = original })
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "tracking.jsonl")
			const history = "existing history\n"
			if err := os.WriteFile(path, []byte(history), 0o600); err != nil {
				t.Fatalf("seed history: %v", err)
			}
			test.fail(t)

			if err := writeRecords(path, []Record{{Timestamp: time.Now(), Command: "gradlew test"}}); err == nil {
				t.Fatal("write records succeeded")
			}
			contents, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read preserved history: %v", err)
			}
			if string(contents) != history {
				t.Fatalf("history changed after failure: %q", contents)
			}
			ownedTemps, err := filepath.Glob(path + ".tmp-*")
			if err != nil {
				t.Fatalf("find owned temps: %v", err)
			}
			if len(ownedTemps) != 0 {
				t.Fatalf("owned temps remain after failure: %v", ownedTemps)
			}
		})
	}
}

func TestRenderTextIncludesRecentHistory(t *testing.T) {
	report := Report{
		Summary: Summary{
			TotalCommands:  2,
			TotalRawTokens: 1000,
			TotalEmitted:   250,
			TotalSaved:     750,
			AvgSavingsPct:  75,
			ByCommand: []CommandAggregate{
				{
					Command:       "gradlew test",
					Count:         2,
					SavedTokens:   750,
					AvgSavingsPct: 75,
				},
			},
		},
		Recent: []Record{
			{
				Timestamp:   time.Date(2026, 3, 15, 12, 0, 0, 0, time.UTC),
				Command:     "gradlew test",
				SavedTokens: 500,
				SavingsPct:  80,
			},
		},
	}

	var out bytes.Buffer
	if err := RenderText(&out, report, true); err != nil {
		t.Fatalf("render text: %v", err)
	}

	text := out.String()
	for _, expected := range []string{
		"build-brief Token Savings (Global Scope)",
		"By Command",
		"Recent Commands",
		"gradlew test",
	} {
		if !strings.Contains(text, expected) {
			t.Fatalf("expected rendered report to contain %q, got %q", expected, text)
		}
	}
	for _, unexpected := range []string{
		"Total exec time",
		"Time",
	} {
		if strings.Contains(text, unexpected) {
			t.Fatalf("expected rendered report not to contain %q, got %q", unexpected, text)
		}
	}
}

func TestRenderTextShowsLocalRecordedPeriodAndDisclosure(t *testing.T) {
	local := time.Local
	day := func(day, hour int) time.Time {
		return time.Date(2026, time.March, day, hour, 0, 0, 0, local)
	}

	tests := []struct {
		name    string
		records []Record
		want    string
	}{
		{
			name:    "missing timestamps are unavailable",
			records: []Record{{Command: "gradlew test", RawTokens: 100, EmittedTokens: 10, SavedTokens: 90, SavingsPct: 90}},
			want:    "Recorded period: unavailable",
		},
		{
			name: "single local calendar day",
			records: []Record{
				{Timestamp: day(15, 22), Command: "gradlew test", RawTokens: 100, EmittedTokens: 10, SavedTokens: 90, SavingsPct: 90},
				{Timestamp: day(15, 1), Command: "gradlew check", RawTokens: 100, EmittedTokens: 10, SavedTokens: 90, SavingsPct: 90},
			},
			want: "Recorded period: 2026-03-15 (1 day, 2 commands)",
		},
		{
			name: "mixed clock order uses inclusive local dates",
			records: []Record{
				{Timestamp: day(5, 1), Command: "gradlew test", RawTokens: 100, EmittedTokens: 10, SavedTokens: 90, SavingsPct: 90},
				{Timestamp: day(2, 23), Command: "gradlew check", RawTokens: 100, EmittedTokens: 10, SavedTokens: 90, SavingsPct: 90},
				{Timestamp: day(4, 12), Command: "gradlew build", RawTokens: 100, EmittedTokens: 10, SavedTokens: 90, SavingsPct: 90},
			},
			want: "Recorded period: 2026-03-02 to 2026-03-05 (4 days, 3 commands)",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			report := Report{Summary: summarize(test.records), recordedPeriod: periodFor(test.records)}
			var out bytes.Buffer
			if err := RenderText(&out, report, false); err != nil {
				t.Fatalf("render text: %v", err)
			}
			if !strings.Contains(out.String(), test.want) {
				t.Fatalf("expected %q in %q", test.want, out.String())
			}
			if !strings.Contains(out.String(), localGainsDisclosure) {
				t.Fatalf("expected local-only disclosure in %q", out.String())
			}
		})
	}
}

func TestRenderTextEmptyReportRetainsMessageAndDisclosure(t *testing.T) {
	var out bytes.Buffer
	if err := RenderText(&out, Report{}, false); err != nil {
		t.Fatalf("render empty report: %v", err)
	}
	if got, want := out.String(), "No gains data yet.\n"+localGainsDisclosure+"\n"; got != want {
		t.Fatalf("expected %q, got %q", want, got)
	}
}

func TestLoadReportPeriodRespectsProjectAndRawFilters(t *testing.T) {
	setTrackingEnv(t)
	local := time.Local
	records := []Record{
		{Timestamp: time.Date(2026, time.March, 1, 9, 0, 0, 0, local), ProjectPath: "/tmp/project-a", Command: "gradlew raw", Mode: "raw", RawTokens: 100, EmittedTokens: 100},
		{Timestamp: time.Date(2026, time.March, 2, 9, 0, 0, 0, local), ProjectPath: "/tmp/project-b", Command: "gradlew other", Mode: "human", RawTokens: 100, EmittedTokens: 10, SavedTokens: 90, SavingsPct: 90},
		{Timestamp: time.Date(2026, time.March, 3, 9, 0, 0, 0, local), ProjectPath: "/tmp/project-a", Command: "gradlew test", Mode: "human", RawTokens: 100, EmittedTokens: 10, SavedTokens: 90, SavingsPct: 90},
	}
	path, err := dbPath()
	if err != nil {
		t.Fatalf("db path: %v", err)
	}
	if err := writeRecords(path, records); err != nil {
		t.Fatalf("seed records: %v", err)
	}

	report, err := LoadReport("/tmp/project-a", false)
	if err != nil {
		t.Fatalf("load project report: %v", err)
	}
	var out bytes.Buffer
	if err := RenderText(&out, report, false); err != nil {
		t.Fatalf("render text: %v", err)
	}
	if !strings.Contains(out.String(), "Recorded period: 2026-03-03 (1 day, 1 command)") {
		t.Fatalf("unexpected filtered period: %q", out.String())
	}
}

func TestRenderJSONContractDoesNotIncludeRecordedPeriodOrDisclosure(t *testing.T) {
	report := Report{
		Summary:        summarize([]Record{{Command: "gradlew test", RawTokens: 100, EmittedTokens: 10, SavedTokens: 90, SavingsPct: 90}}),
		recordedPeriod: periodFor([]Record{{Timestamp: time.Now()}}),
	}
	var out bytes.Buffer
	if err := RenderJSON(&out, report); err != nil {
		t.Fatalf("render json: %v", err)
	}
	for _, unexpected := range []string{"recorded_period", "Recorded period", localGainsDisclosure} {
		if strings.Contains(out.String(), unexpected) {
			t.Fatalf("json contract changed with %q: %s", unexpected, out.String())
		}
	}
}

func TestRenderJSONOmitsTimeFields(t *testing.T) {
	report := Report{
		Summary: Summary{
			TotalCommands:  1,
			TotalRawTokens: 400,
			TotalEmitted:   100,
			TotalSaved:     300,
			AvgSavingsPct:  75,
			ByCommand: []CommandAggregate{
				{
					Command:       "gradlew test",
					Count:         1,
					SavedTokens:   300,
					AvgSavingsPct: 75,
				},
			},
		},
		Recent: []Record{
			{
				Timestamp:     time.Date(2026, 3, 15, 12, 0, 0, 0, time.UTC),
				Command:       "gradlew test",
				SavedTokens:   300,
				SavingsPct:    75,
				ExecTimeMs:    1234,
				RawTokens:     400,
				EmittedTokens: 100,
			},
		},
	}

	var out bytes.Buffer
	if err := RenderJSON(&out, report); err != nil {
		t.Fatalf("render json: %v", err)
	}

	text := out.String()
	for _, unexpected := range []string{
		"exec_time_ms",
		"total_time_ms",
		"avg_time_ms",
	} {
		if strings.Contains(text, unexpected) {
			t.Fatalf("expected rendered json not to contain %q, got %q", unexpected, text)
		}
	}

	var decoded map[string]any
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
		t.Fatalf("decode json: %v", err)
	}
}

func TestSummarizeUsesWeightedOverallSavingsPct(t *testing.T) {
	records := []Record{
		{
			Command:       "gradlew big",
			RawTokens:     1000,
			EmittedTokens: 900,
			SavedTokens:   100,
			SavingsPct:    10,
		},
		{
			Command:       "gradlew tiny",
			RawTokens:     10,
			EmittedTokens: 0,
			SavedTokens:   10,
			SavingsPct:    100,
		},
	}

	summary := summarize(records)

	if summary.TotalRawTokens != 1010 || summary.TotalEmitted != 900 || summary.TotalSaved != 110 {
		t.Fatalf("unexpected aggregate totals: %+v", summary)
	}

	want := SavingsPct(summary.TotalRawTokens, summary.TotalEmitted)
	if summary.AvgSavingsPct != want {
		t.Fatalf("expected weighted overall savings pct %.6f, got %.6f", want, summary.AvgSavingsPct)
	}
	if summary.AvgSavingsPct == 55 {
		t.Fatalf("expected weighted overall savings pct, got naive average %.2f", summary.AvgSavingsPct)
	}
}

func TestLoadReportExcludesRawModeRunsFromGains(t *testing.T) {
	setTrackingEnv(t)

	if err := RecordRun(Record{
		Timestamp:     time.Now().Add(-time.Minute),
		ProjectPath:   "/tmp/project",
		Command:       "gradlew assembleDebug",
		Mode:          "raw",
		RawTokens:     1000,
		EmittedTokens: 1000,
		SavedTokens:   0,
		SavingsPct:    0,
	}); err != nil {
		t.Fatalf("record raw run: %v", err)
	}

	if err := RecordRun(Record{
		Timestamp:     time.Now(),
		ProjectPath:   "/tmp/project",
		Command:       "gradlew assembleDebug",
		Mode:          "human",
		RawTokens:     1000,
		EmittedTokens: 100,
		SavedTokens:   900,
		SavingsPct:    90,
	}); err != nil {
		t.Fatalf("record human run: %v", err)
	}

	report, err := LoadReport("", true)
	if err != nil {
		t.Fatalf("load report: %v", err)
	}

	if report.Summary.TotalCommands != 1 {
		t.Fatalf("expected only human runs in gains report, got %d commands", report.Summary.TotalCommands)
	}
	if report.Summary.TotalSaved != 900 || report.Summary.TotalRawTokens != 1000 || report.Summary.TotalEmitted != 100 {
		t.Fatalf("unexpected filtered totals: %+v", report.Summary)
	}
	if len(report.Recent) != 1 || report.Recent[0].Mode != "human" {
		t.Fatalf("expected recent history to exclude raw runs, got %+v", report.Recent)
	}
	if len(report.Summary.ByCommand) != 1 || report.Summary.ByCommand[0].Count != 1 {
		t.Fatalf("expected by-command aggregation to exclude raw runs, got %+v", report.Summary.ByCommand)
	}
}

func TestLoadReportNormalizesHistoricCommandLabels(t *testing.T) {
	setTrackingEnv(t)

	if err := RecordRun(Record{
		Timestamp:     time.Now(),
		ProjectPath:   "/tmp/project",
		Command:       "gradlew ./gradlew build",
		Mode:          "human",
		RawTokens:     100,
		EmittedTokens: 10,
		SavedTokens:   90,
		SavingsPct:    90,
	}); err != nil {
		t.Fatalf("record run: %v", err)
	}

	report, err := LoadReport("", true)
	if err != nil {
		t.Fatalf("load report: %v", err)
	}

	if len(report.Summary.ByCommand) != 1 || report.Summary.ByCommand[0].Command != "gradlew build" {
		t.Fatalf("expected normalized by-command label, got %+v", report.Summary.ByCommand)
	}
	if len(report.Recent) != 1 || report.Recent[0].Command != "gradlew build" {
		t.Fatalf("expected normalized recent label, got %+v", report.Recent)
	}
}

func TestRecordRunScrubsLegacySensitiveCommandsBeforeRewrite(t *testing.T) {
	setTrackingEnv(t)

	path, err := dbPath()
	if err != nil {
		t.Fatalf("db path: %v", err)
	}
	legacySecret := "legacy quoted project secret"
	if err := writeRecords(path, []Record{
		{
			Timestamp:     time.Now().Add(-time.Minute),
			ProjectPath:   "/tmp/project",
			Command:       "gradlew test -P 'legacy.project=" + legacySecret + "'",
			Mode:          "human",
			RawTokens:     100,
			EmittedTokens: 10,
			SavedTokens:   90,
			SavingsPct:    90,
		},
	}); err != nil {
		t.Fatalf("seed legacy records: %v", err)
	}

	if err := RecordRun(Record{
		Timestamp:     time.Now(),
		ProjectPath:   "/tmp/project",
		Command:       "gradlew test",
		Mode:          "human",
		RawTokens:     100,
		EmittedTokens: 10,
		SavedTokens:   90,
		SavingsPct:    90,
	}); err != nil {
		t.Fatalf("rewrite tracking records: %v", err)
	}

	stored, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read rewritten tracking history: %v", err)
	}
	if strings.Contains(string(stored), legacySecret) {
		t.Fatalf("rewritten tracking history retained legacy secret: %s", stored)
	}
	if !strings.Contains(string(stored), "redacted") {
		t.Fatalf("rewritten tracking history did not retain a redaction marker: %s", stored)
	}
}

func TestRecordRunMigratesKnownSafePredecessorLabels(t *testing.T) {
	setTrackingEnv(t)

	path, err := dbPath()
	if err != nil {
		t.Fatalf("db path: %v", err)
	}

	legacy := []struct {
		command string
		want    string
	}{
		{
			command: "gradlew :app:assembleDebug --tests com.example.SafeTest -P<redacted>",
			want:    "v2:gradlew :app:assembleDebug --tests com.example.SafeTest -P<redacted>",
		},
		{
			command: "gradlew :app:assembleDebug --tests com.example.SafeTest -P <redacted>",
			want:    "v2:gradlew :app:assembleDebug --tests com.example.SafeTest -P <redacted>",
		},
		{
			command: "gradlew :app:assembleDebug --tests com.example.SafeTest -D<redacted>",
			want:    "v2:gradlew :app:assembleDebug --tests com.example.SafeTest -D<redacted>",
		},
		{
			command: "gradlew :app:assembleDebug --tests com.example.SafeTest -D <redacted>",
			want:    "v2:gradlew :app:assembleDebug --tests com.example.SafeTest -D <redacted>",
		},
		{
			command: "gradlew :app:assembleDebug --tests com.example.SafeTest --project-prop <redacted>",
			want:    "v2:gradlew :app:assembleDebug --tests com.example.SafeTest --project-prop <redacted>",
		},
		{
			command: "gradlew :app:assembleDebug --tests com.example.SafeTest --project-prop=<redacted>",
			want:    "v2:gradlew :app:assembleDebug --tests com.example.SafeTest --project-prop=<redacted>",
		},
		{
			command: "gradlew :app:assembleDebug --tests com.example.SafeTest --system-prop <redacted>",
			want:    "v2:gradlew :app:assembleDebug --tests com.example.SafeTest --system-prop <redacted>",
		},
		{
			command: "gradlew :app:assembleDebug --tests com.example.SafeTest --system-prop=<redacted>",
			want:    "v2:gradlew :app:assembleDebug --tests com.example.SafeTest --system-prop=<redacted>",
		},
	}

	seeded := make([]Record, 0, len(legacy))
	for index, item := range legacy {
		seeded = append(seeded, Record{
			Timestamp:     time.Now().Add(-time.Duration(len(legacy)-index) * time.Minute),
			ProjectPath:   "/tmp/project",
			Command:       item.command,
			Mode:          "human",
			RawTokens:     100,
			EmittedTokens: 10,
			SavedTokens:   90,
			SavingsPct:    90,
		})
	}
	if err := writeRecords(path, seeded); err != nil {
		t.Fatalf("seed legacy records: %v", err)
	}

	if err := RecordRun(Record{
		Timestamp:     time.Now(),
		ProjectPath:   "/tmp/project",
		Command:       "gradlew check",
		Mode:          "human",
		RawTokens:     100,
		EmittedTokens: 10,
		SavedTokens:   90,
		SavingsPct:    90,
	}); err != nil {
		t.Fatalf("rewrite tracking records: %v", err)
	}

	records, err := loadRecords(path)
	if err != nil {
		t.Fatalf("load rewritten tracking history: %v", err)
	}
	if len(records) != len(legacy)+1 {
		t.Fatalf("expected %d rewritten records, got %d", len(legacy)+1, len(records))
	}
	for index, item := range legacy {
		if records[index].Command != item.want {
			t.Fatalf("expected stored command %q, got %q", item.want, records[index].Command)
		}
	}

	report, err := LoadReport("", true)
	if err != nil {
		t.Fatalf("load report: %v", err)
	}
	for _, item := range legacy {
		want := strings.TrimPrefix(item.want, "v2:")
		found := false
		for _, record := range report.Recent {
			if record.Command == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("report lost migrated safe label %q: %+v", want, report.Recent)
		}
	}
}

func TestRecordRunRedactsUnrecoverableLegacySensitiveLabels(t *testing.T) {
	setTrackingEnv(t)

	path, err := dbPath()
	if err != nil {
		t.Fatalf("db path: %v", err)
	}

	legacy := []struct {
		command   string
		fragments []string
	}{
		{
			command:   "gradlew test -Pproject.key=pOneSecret pTwoSecret pThreeSecret",
			fragments: []string{"pOneSecret", "pTwoSecret", "pThreeSecret"},
		},
		{
			command:   "gradlew test -Dsystem.key=dOneSecret dTwoSecret dThreeSecret",
			fragments: []string{"dOneSecret", "dTwoSecret", "dThreeSecret"},
		},
		{
			command:   "gradlew test --project-prop project.key=ppOneSecret ppTwoSecret ppThreeSecret",
			fragments: []string{"ppOneSecret", "ppTwoSecret", "ppThreeSecret"},
		},
		{
			command:   "gradlew test --system-prop system.key=spOneSecret spTwoSecret spThreeSecret",
			fragments: []string{"spOneSecret", "spTwoSecret", "spThreeSecret"},
		},
	}

	seeded := make([]Record, 0, len(legacy))
	for index, item := range legacy {
		seeded = append(seeded, Record{
			Timestamp:     time.Now().Add(-time.Duration(index+1) * time.Minute),
			ProjectPath:   "/tmp/project",
			Command:       item.command,
			Mode:          "human",
			RawTokens:     100,
			EmittedTokens: 10,
			SavedTokens:   90,
			SavingsPct:    90,
		})
	}
	if err := writeRecords(path, seeded); err != nil {
		t.Fatalf("seed legacy records: %v", err)
	}

	if err := RecordRun(Record{
		Timestamp:     time.Now(),
		ProjectPath:   "/tmp/project",
		Command:       "gradlew check",
		Mode:          "human",
		RawTokens:     100,
		EmittedTokens: 10,
		SavedTokens:   90,
		SavingsPct:    90,
	}); err != nil {
		t.Fatalf("rewrite tracking records: %v", err)
	}

	stored, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read rewritten tracking history: %v", err)
	}
	report, err := LoadReport("", true)
	if err != nil {
		t.Fatalf("load report: %v", err)
	}

	var text bytes.Buffer
	if err := RenderText(&text, report, true); err != nil {
		t.Fatalf("render text: %v", err)
	}
	var jsonOutput bytes.Buffer
	if err := RenderJSON(&jsonOutput, report); err != nil {
		t.Fatalf("render json: %v", err)
	}
	observed := string(stored) + text.String() + jsonOutput.String()
	for _, item := range legacy {
		for _, fragment := range item.fragments {
			if strings.Contains(observed, fragment) {
				t.Fatalf("legacy secret fragment %q leaked: %s", fragment, observed)
			}
		}
	}

	redactedLabels := 0
	for _, record := range report.Recent {
		if record.Command == "<redacted legacy command>" {
			redactedLabels++
		}
	}
	if redactedLabels != len(legacy) {
		t.Fatalf("expected %d redacted legacy labels, got %d: %+v", len(legacy), redactedLabels, report.Recent)
	}
}

func BenchmarkGainsHistory(b *testing.B) {
	setTrackingEnv(b)
	path, err := dbPath()
	if err != nil {
		b.Fatal(err)
	}
	now := time.Now()
	commands := []string{"gradlew test", "gradlew :app:assembleDebug", "gradle check", "gradlew lint"}
	records := make([]Record, 10000)
	for i := range records {
		records[i] = Record{
			Timestamp:   now.Add(-time.Duration(i) * time.Minute),
			ProjectPath: "/project", Command: commands[i%len(commands)], Mode: "human",
			Success: true, RawTokens: 2000, EmittedTokens: 100, SavedTokens: 1900,
		}
	}
	if err := writeRecords(path, records); err != nil {
		b.Fatal(err)
	}
	original, err := os.ReadFile(path)
	if err != nil {
		b.Fatal(err)
	}
	b.Run("report", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			report, err := LoadReport("", true)
			if err != nil || report.Summary.TotalCommands != len(records) || len(report.Recent) != recentLimit {
				b.Fatalf("got %d commands, %d recent, %v", report.Summary.TotalCommands, len(report.Recent), err)
			}
		}
	})
	b.Run("record", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			b.StopTimer()
			if err := os.WriteFile(path, original, 0o600); err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
			if err := RecordRun(records[0]); err != nil {
				b.Fatal(err)
			}
		}
		got, err := loadRecords(path)
		if err != nil || len(got) != len(records)+1 {
			b.Fatalf("got %d records, %v", len(got), err)
		}
	})
}

func setTrackingEnv(t testing.TB) string {
	t.Helper()
	home := t.TempDir()
	configDir := filepath.Join(home, ".config")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", configDir)
	t.Setenv("AppData", configDir)
	return configDir
}
