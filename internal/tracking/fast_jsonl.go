package tracking

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"build-brief/internal/gradle"
)

const (
	trackingStateVersion = 2
	trackingStateSuffix  = ".state"
	reclaimCheckInterval = 50 * time.Millisecond
	initialLockBackoff   = 1 * time.Millisecond
	initialGuardBackoff  = 200 * time.Microsecond
)

type trackingState struct {
	Version         int   `json:"v"`
	Size            int64 `json:"s"`
	ModTimeUnixNano int64 `json:"m"`
	OldestUnixNano  int64 `json:"o"`
}

func trackingStatePath(path string) string {
	return path + trackingStateSuffix
}

func readTrackingState(path string) (trackingState, bool) {
	statePath := trackingStatePath(path)
	if err := rejectSymlink(statePath, "tracking state"); err != nil {
		return trackingState{}, false
	}
	data, err := os.ReadFile(statePath)
	if err != nil || len(data) == 0 || len(data) > 512 {
		return trackingState{}, false
	}
	var state trackingState
	if err := json.Unmarshal(data, &state); err != nil || state.Version != trackingStateVersion || state.Size <= 0 {
		return trackingState{}, false
	}
	return state, true
}

func writeTrackingState(path string, state trackingState) {
	statePath := trackingStatePath(path)
	if err := rejectSymlink(statePath, "tracking state"); err != nil {
		return
	}
	data, err := json.Marshal(state)
	if err != nil {
		return
	}
	f, err := os.OpenFile(statePath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return
	}
	if runtime.GOOS != "windows" {
		_ = f.Chmod(0o600)
	}
	_, _ = f.Write(data)
	_ = f.Close()
}

func removeTrackingState(path string) {
	_ = os.Remove(trackingStatePath(path))
}

func tryAppendRecord(path string, record Record, cutoff time.Time) (bool, error) {
	state, ok := readTrackingState(path)
	if !ok || state.OldestUnixNano <= cutoff.UnixNano() {
		return false, nil
	}
	if err := rejectSymlink(path, "tracking file"); err != nil {
		return false, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if !info.Mode().IsRegular() || info.Size() != state.Size || info.ModTime().UnixNano() != state.ModTimeUnixNano {
		return false, nil
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return false, nil
	}

	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	if err := encodeTrackingRecord(encoder, record); err != nil {
		return false, err
	}

	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return false, err
	}
	finfo, err := file.Stat()
	if err != nil || !os.SameFile(info, finfo) || finfo.Size() != state.Size {
		_ = file.Close()
		return false, nil
	}
	if _, err := file.Write(buf.Bytes()); err != nil {
		_ = file.Close()
		removeTrackingState(path)
		return false, err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		removeTrackingState(path)
		return false, err
	}
	if err := file.Close(); err != nil {
		removeTrackingState(path)
		return false, err
	}

	if after, err := os.Lstat(path); err == nil && after.Mode().IsRegular() {
		oldest := state.OldestUnixNano
		if ts := record.Timestamp.UnixNano(); ts < oldest {
			oldest = ts
		}
		writeTrackingState(path, trackingState{
			Version:         trackingStateVersion,
			Size:            after.Size(),
			ModTimeUnixNano: after.ModTime().UnixNano(),
			OldestUnixNano:  oldest,
		})
	} else {
		removeTrackingState(path)
	}
	return true, nil
}

// compactAndAppendRecord streams existing JSONL records into an atomic temp
// file, passing already-clean, non-expired canonical lines through verbatim
// without json.Unmarshal/Marshal reflection.
func compactAndAppendRecord(path string, record Record, cutoff time.Time) (err error) {
	var inFile *os.File
	inFile, err = os.Open(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if inFile != nil {
		defer inFile.Close()
	}

	file, err := createTrackingTemp(filepath.Dir(path), filepath.Base(path)+".tmp-")
	if err != nil {
		return err
	}
	tmpPath := file.Name()
	closed := false
	cleanup := true
	defer func() {
		if cleanup {
			if !closed {
				err = errors.Join(err, file.Close())
			}
			err = errors.Join(err, os.Remove(tmpPath))
		}
	}()

	if err := file.Chmod(0o600); err != nil {
		return err
	}

	buffer := bufio.NewWriterSize(file, 64*1024)
	encoder := json.NewEncoder(buffer)
	sanitize := commandLabels(gradle.SanitizeTrackingLine)

	oldestNano := record.Timestamp.UnixNano()
	if inFile != nil {
		scanner := bufio.NewScanner(inFile)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		var rec Record
		var tzOff int
		var tzLoc *time.Location
		for scanner.Scan() {
			line := bytes.TrimSpace(scanner.Bytes())
			if len(line) == 0 {
				continue
			}
			rec = Record{}
			if parseCanonicalRecord(line, &rec, &tzOff, &tzLoc) {
				if !rec.Timestamp.After(cutoff) {
					continue
				}
				if ts := rec.Timestamp.UnixNano(); ts < oldestNano {
					oldestNano = ts
				}
				sanitized := sanitize(rec.Command)
				if sanitized == rec.Command {
					if _, err := buffer.Write(line); err != nil {
						return err
					}
					if err := buffer.WriteByte('\n'); err != nil {
						return err
					}
					continue
				}
				rec.Command = sanitized
				if err := encodeTrackingRecord(encoder, rec); err != nil {
					return err
				}
				continue
			}

			if err := json.Unmarshal(line, &rec); err != nil {
				continue
			}
			if !rec.Timestamp.After(cutoff) {
				continue
			}
			if ts := rec.Timestamp.UnixNano(); ts < oldestNano {
				oldestNano = ts
			}
			rec.Command = sanitize(rec.Command)
			if err := encodeTrackingRecord(encoder, rec); err != nil {
				return err
			}
		}
		if err := scanner.Err(); err != nil {
			return err
		}
	}

	if err := encodeTrackingRecord(encoder, record); err != nil {
		return err
	}
	if err := buffer.Flush(); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	closed = true
	if err := renameTrackingFile(tmpPath, path); err != nil {
		return err
	}
	cleanup = false

	if after, err := os.Lstat(path); err == nil && after.Mode().IsRegular() {
		writeTrackingState(path, trackingState{
			Version:         trackingStateVersion,
			Size:            after.Size(),
			ModTimeUnixNano: after.ModTime().UnixNano(),
			OldestUnixNano:  oldestNano,
		})
	} else {
		removeTrackingState(path)
	}
	return nil
}

func loadReportStreaming(path, projectPath string, history bool) (Report, error) {
	file, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Report{ScopeProject: projectPath, Summary: Summary{ByCommand: []CommandAggregate{}}}, nil
		}
		return Report{}, err
	}
	defer file.Close()

	cleanProject := ""
	if projectPath != "" {
		cleanProject = filepath.Clean(projectPath)
	}
	normalize := commandLabels(normalizeHistoricCommand)

	var summary Summary
	commandStats := make(map[string]*CommandAggregate, 16)
	var recPeriod period
	var recent []Record
	if history {
		recent = make([]Record, 0, recentLimit)
	}

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var rec Record
	var tzOff int
	var tzLoc *time.Location
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		rec = Record{}
		if !parseCanonicalRecord(line, &rec, &tzOff, &tzLoc) {
			if err := json.Unmarshal(line, &rec); err != nil {
				continue
			}
		}
		if cleanProject != "" {
			if rec.ProjectPath != cleanProject && filepath.Clean(rec.ProjectPath) != cleanProject {
				continue
			}
		}
		if strings.EqualFold(rec.Mode, "raw") {
			continue
		}

		cmd := normalize(rec.Command)
		summary.TotalCommands++
		summary.TotalRawTokens += rec.RawTokens
		summary.TotalEmitted += rec.EmittedTokens
		summary.TotalSaved += rec.SavedTokens

		agg := commandStats[cmd]
		if agg == nil {
			agg = &CommandAggregate{Command: cmd}
			commandStats[cmd] = agg
		}
		agg.Count++
		agg.SavedTokens += rec.SavedTokens
		agg.AvgSavingsPct += rec.SavingsPct

		if !rec.Timestamp.IsZero() {
			if recPeriod.count == 0 {
				recPeriod.start = rec.Timestamp
				recPeriod.end = rec.Timestamp
			} else {
				if rec.Timestamp.Before(recPeriod.start) {
					recPeriod.start = rec.Timestamp
				}
				if rec.Timestamp.After(recPeriod.end) {
					recPeriod.end = rec.Timestamp
				}
			}
			recPeriod.count++
		}

		if history {
			if len(recent) < recentLimit || rec.Timestamp.After(recent[len(recent)-1].Timestamp) {
				// Clone strings only for the <= 15 records retained in Recent.
				rec.Command = cmd
				rec.ProjectPath = strings.Clone(rec.ProjectPath)
				rec.Mode = strings.Clone(rec.Mode)
				rec.RawLogPath = strings.Clone(rec.RawLogPath)
				insertRecent(&recent, rec)
			}
		}
	}
	if err := scanner.Err(); err != nil && !errors.Is(err, io.EOF) {
		return Report{}, err
	}

	if summary.TotalCommands > 0 {
		summary.AvgSavingsPct = SavingsPct(summary.TotalRawTokens, summary.TotalEmitted)
	}
	summary.ByCommand = make([]CommandAggregate, 0, len(commandStats))
	for _, agg := range commandStats {
		agg.AvgSavingsPct /= float64(agg.Count)
		summary.ByCommand = append(summary.ByCommand, *agg)
	}
	sortCommandAggregates(summary.ByCommand)
	if len(summary.ByCommand) > 10 {
		summary.ByCommand = summary.ByCommand[:10]
	}

	return Report{
		ScopeProject:   projectPath,
		Summary:        summary,
		Recent:         recent,
		recordedPeriod: recPeriod,
	}, nil
}

func insertRecent(recent *[]Record, rec Record) {
	s := *recent
	pos := len(s)
	for pos > 0 && rec.Timestamp.After(s[pos-1].Timestamp) {
		pos--
	}
	if len(s) < recentLimit {
		s = append(s, Record{})
	} else if pos >= recentLimit {
		return
	}
	copy(s[pos+1:], s[pos:])
	s[pos] = rec
	*recent = s
}

func sortCommandAggregates(items []CommandAggregate) {
	for i := 1; i < len(items); i++ {
		cur := items[i]
		j := i - 1
		for j >= 0 && (items[j].SavedTokens < cur.SavedTokens || (items[j].SavedTokens == cur.SavedTokens && items[j].Command > cur.Command)) {
			items[j+1] = items[j]
			j--
		}
		items[j+1] = cur
	}
}

// parseCanonicalRecord decodes flat JSONL Record objects without encoding/json
// reflection. Any backslash escape, control character, unknown key, or syntax
// anomaly returns false so the caller falls back to json.Unmarshal.
func parseCanonicalRecord(line []byte, rec *Record, tzOff *int, tzLoc **time.Location) bool {
	n := len(line)
	i := skipWS(line, 0)
	if i >= n || line[i] != '{' {
		return false
	}
	i = skipWS(line, i+1)
	if i < n && line[i] == '}' {
		return skipWS(line, i+1) == n
	}

	for {
		key, next, ok := scanPlainJSONString(line, i)
		if !ok {
			return false
		}
		i = skipWS(line, next)
		if i >= n || line[i] != ':' {
			return false
		}
		i = skipWS(line, i+1)
		if i >= n {
			return false
		}

		switch string(key) {
		case "timestamp":
			val, end, ok := scanPlainJSONString(line, i)
			if !ok {
				return false
			}
			ts, ok := parseFastRFC3339(val, tzOff, tzLoc)
			if !ok {
				return false
			}
			rec.Timestamp = ts
			i = end
		case "project_path":
			val, end, ok := scanPlainJSONString(line, i)
			if !ok {
				return false
			}
			rec.ProjectPath = bytesToString(val)
			i = end
		case "command":
			val, end, ok := scanPlainJSONString(line, i)
			if !ok {
				return false
			}
			rec.Command = bytesToString(val)
			i = end
		case "mode":
			val, end, ok := scanPlainJSONString(line, i)
			if !ok {
				return false
			}
			rec.Mode = bytesToString(val)
			i = end
		case "raw_log_path":
			val, end, ok := scanPlainJSONString(line, i)
			if !ok {
				return false
			}
			rec.RawLogPath = bytesToString(val)
			i = end
		case "success":
			if bytes.HasPrefix(line[i:], []byte("true")) {
				rec.Success = true
				i += 4
			} else if bytes.HasPrefix(line[i:], []byte("false")) {
				rec.Success = false
				i += 5
			} else {
				return false
			}
		case "raw_tokens":
			v, end, ok := scanJSONInt(line, i)
			if !ok {
				return false
			}
			rec.RawTokens = v
			i = end
		case "emitted_tokens":
			v, end, ok := scanJSONInt(line, i)
			if !ok {
				return false
			}
			rec.EmittedTokens = v
			i = end
		case "saved_tokens":
			v, end, ok := scanJSONInt(line, i)
			if !ok {
				return false
			}
			rec.SavedTokens = v
			i = end
		case "failed_tasks":
			v, end, ok := scanJSONInt(line, i)
			if !ok {
				return false
			}
			rec.FailedTasks = v
			i = end
		case "passed_tests":
			v, end, ok := scanJSONInt(line, i)
			if !ok {
				return false
			}
			rec.PassedTests = v
			i = end
		case "failed_tests":
			v, end, ok := scanJSONInt(line, i)
			if !ok {
				return false
			}
			rec.FailedTests = v
			i = end
		case "savings_pct":
			v, end, ok := scanJSONFloat(line, i)
			if !ok {
				return false
			}
			rec.SavingsPct = v
			i = end
		default:
			return false
		}

		i = skipWS(line, i)
		if i >= n {
			return false
		}
		if line[i] == ',' {
			i = skipWS(line, i+1)
			continue
		}
		if line[i] == '}' {
			return skipWS(line, i+1) == n
		}
		return false
	}
}

func bytesToString(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	return unsafe.String(unsafe.SliceData(b), len(b))
}

func skipWS(b []byte, i int) int {
	for i < len(b) {
		switch b[i] {
		case ' ', '\t', '\r', '\n':
			i++
		default:
			return i
		}
	}
	return i
}

func scanPlainJSONString(b []byte, i int) ([]byte, int, bool) {
	if i >= len(b) || b[i] != '"' {
		return nil, 0, false
	}
	start := i + 1
	for j := start; j < len(b); j++ {
		c := b[j]
		if c == '"' {
			return b[start:j], j + 1, true
		}
		if c == '\\' || c < 0x20 || c >= 0x80 {
			return nil, 0, false
		}
	}
	return nil, 0, false
}

func scanJSONInt(b []byte, i int) (int, int, bool) {
	neg := false
	if i < len(b) && b[i] == '-' {
		neg = true
		i++
	}
	if i >= len(b) || b[i] < '0' || b[i] > '9' {
		return 0, 0, false
	}
	if b[i] == '0' && i+1 < len(b) && b[i+1] >= '0' && b[i+1] <= '9' {
		return 0, 0, false
	}
	var v int64
	for i < len(b) && b[i] >= '0' && b[i] <= '9' {
		v = v*10 + int64(b[i]-'0')
		if v > 1<<30 {
			return 0, 0, false
		}
		i++
	}
	if i < len(b) && (b[i] == '.' || b[i] == 'e' || b[i] == 'E') {
		return 0, 0, false
	}
	if neg {
		v = -v
	}
	return int(v), i, true
}

func scanJSONFloat(b []byte, i int) (float64, int, bool) {
	start := i
	if i < len(b) && b[i] == '-' {
		i++
	}
	numStart := i
	digits := 0
	for i < len(b) && b[i] >= '0' && b[i] <= '9' {
		i++
		digits++
	}
	if digits == 0 || (digits > 1 && b[numStart] == '0') {
		return 0, 0, false
	}
	if i < len(b) && b[i] == '.' {
		i++
		frac := 0
		for i < len(b) && b[i] >= '0' && b[i] <= '9' {
			i++
			frac++
		}
		if frac == 0 {
			return 0, 0, false
		}
	}
	if i < len(b) && (b[i] == 'e' || b[i] == 'E') {
		return 0, 0, false
	}
	f, err := strconv.ParseFloat(unsafe.String(unsafe.SliceData(b[start:i]), i-start), 64)
	if err != nil {
		return 0, 0, false
	}
	return f, i, true
}

func parseFastRFC3339(b []byte, tzOff *int, tzLoc **time.Location) (time.Time, bool) {
	// Minimum: YYYY-MM-DDTHH:MM:SSZ (20 bytes)
	if len(b) < 20 || b[4] != '-' || b[7] != '-' || b[10] != 'T' || b[13] != ':' || b[16] != ':' {
		return time.Time{}, false
	}
	year, ok1 := parseDigits(b[0:4])
	month, ok2 := parseDigits(b[5:7])
	day, ok3 := parseDigits(b[8:10])
	hour, ok4 := parseDigits(b[11:13])
	minute, ok5 := parseDigits(b[14:16])
	sec, ok6 := parseDigits(b[17:19])
	if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 {
		return time.Time{}, false
	}
	if month < 1 || month > 12 || day < 1 || day > 31 || hour > 23 || minute > 59 || sec > 59 {
		return time.Time{}, false
	}
	i := 19
	nsec := 0
	if i < len(b) && b[i] == '.' {
		i++
		mul := 100_000_000
		digits := 0
		for i < len(b) && b[i] >= '0' && b[i] <= '9' {
			if digits >= 9 {
				return time.Time{}, false
			}
			nsec += int(b[i]-'0') * mul
			mul /= 10
			digits++
			i++
		}
		if digits == 0 {
			return time.Time{}, false
		}
	}
	var loc *time.Location
	if i == len(b)-1 && b[i] == 'Z' {
		loc = time.UTC
	} else if i+6 == len(b) && (b[i] == '+' || b[i] == '-') && b[i+3] == ':' {
		oh, okH := parseDigits(b[i+1 : i+3])
		om, okM := parseDigits(b[i+4 : i+6])
		if !okH || !okM || oh > 23 || om > 59 {
			return time.Time{}, false
		}
		offset := (oh*60 + om) * 60
		if b[i] == '-' {
			offset = -offset
		}
		if offset == 0 && b[i] == '+' {
			loc = time.UTC
		} else {
			loc = cachedFixedZone(offset, tzOff, tzLoc)
		}
	} else {
		return time.Time{}, false
	}
	t := time.Date(year, time.Month(month), day, hour, minute, sec, nsec, loc)
	if t.Year() != year || int(t.Month()) != month || t.Day() != day {
		return time.Time{}, false
	}
	return t, true
}

func parseDigits(b []byte) (int, bool) {
	v := 0
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0, false
		}
		v = v*10 + int(c-'0')
	}
	return v, true
}

func cachedFixedZone(offset int, lastOffset *int, lastLoc **time.Location) *time.Location {
	if *lastLoc != nil && *lastOffset == offset {
		return *lastLoc
	}
	loc := time.FixedZone("", offset)
	*lastOffset = offset
	*lastLoc = loc
	return loc
}
