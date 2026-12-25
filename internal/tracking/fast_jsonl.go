package tracking

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"build-brief/internal/gradle"
)

const (
	maxNewRecordBytes = 1 << 20 // includes the trailing newline
	// Allow existing 1 MiB lines to grow when migrated. JSON escaping alone
	// can turn one input byte into six, before adding missing record fields.
	maxHistoryLineBytes  = 8 * maxNewRecordBytes
	reclaimCheckInterval = 50 * time.Millisecond
	initialLockBackoff   = 1 * time.Millisecond
	initialGuardBackoff  = 200 * time.Microsecond
)

var maxMigratedRecordBytes = maxHistoryLineBytes

// isValidExpandedRecord reports whether an on-disk line larger than
// maxNewRecordBytes matches canonical sanitized writer output that could
// have expanded from a valid <= maxNewRecordBytes record during migration.
func isValidExpandedRecord(rawLine []byte, rec Record) bool {
	if len(rawLine)+1 > maxHistoryLineBytes {
		return false
	}
	if bytes.IndexByte(rawLine, '\r') >= 0 || len(rawLine) != len(bytes.TrimSpace(rawLine)) {
		return false
	}
	if rec.Command != gradle.SanitizeTrackingLine(rec.Command) {
		return false
	}
	if minPreMigrationPayloadBytes(rec) >= maxNewRecordBytes {
		return false
	}
	var canonical bytes.Buffer
	canonical.Grow(len(rawLine) + 1)
	encoder := json.NewEncoder(&canonical)
	if err := encoder.Encode(rec); err != nil {
		return false
	}
	encoded := bytes.TrimSuffix(canonical.Bytes(), []byte("\n"))
	return bytes.Equal(encoded, rawLine)
}

func minPreMigrationPayloadBytes(rec Record) int {
	cmd := strings.TrimPrefix(rec.Command, "v2:")
	minCmd := minJSONStringBytes(cmd) - 9*strings.Count(cmd, "<redacted>")
	// Long property flags can have an empty suffix, so all ten bytes are new.
	for arg := range strings.SplitSeq(cmd, " ") {
		if arg == "--project-prop=<redacted>" || arg == "--system-prop=<redacted>" {
			minCmd--
		}
	}
	if minCmd < 0 {
		minCmd = 0
	}
	return minJSONStringBytes(rec.ProjectPath) + minCmd + minJSONStringBytes(rec.Mode) + minJSONStringBytes(rec.RawLogPath)
}

func carriesPropertySyntax(command string) bool {
	return strings.Contains(command, "-P") || strings.Contains(command, "-D") ||
		strings.Contains(command, "--project-prop") || strings.Contains(command, "--system-prop")
}

func stableMigratedCommand(command string) string {
	// Once quoted arguments have been flattened, newly exposed property
	// values no longer have reliable boundaries.
	const maxPasses = 8
	for pass := 0; pass < maxPasses; pass++ {
		next := gradle.SanitizeTrackingLine(command)
		if next == command {
			return command
		}
		if pass > 0 && (carriesPropertySyntax(command) || carriesPropertySyntax(next)) {
			break
		}
		command = next
	}
	return gradle.SanitizeTrackingLine("<redacted legacy command>")
}

// Count escapes required by JSON, excluding the encoder's optional HTML escapes.
func minJSONStringBytes(s string) int {
	// A single invalid source byte decodes to the three-byte replacement rune.
	n := len(s) - 2*strings.Count(s, "\uFFFD")
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"', '\\', '\b', '\f', '\n', '\r', '\t':
			n++
		default:
			if s[i] < 0x20 {
				n += 5
			}
		}
	}
	return n
}

func historyScanner(r io.Reader) *bufio.Scanner {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), maxHistoryLineBytes)
	discard := false
	scanner.Split(func(data []byte, atEOF bool) (int, []byte, error) {
		advance, line, err := bufio.ScanLines(data, atEOF)
		if advance == 0 && len(data) == maxHistoryLineBytes {
			// Skip the entire oversized record, including its final fragment.
			discard = true
			return len(data), nil, nil
		}
		if discard && advance > 0 {
			discard = false
			return advance, data[:0], nil
		}
		return advance, line, err
	})
	return scanner
}

// compactAndAppendRecord streams existing JSONL records into an atomic temp
// file, passing already-clean, non-expired canonical lines through verbatim
// without json.Unmarshal/Marshal reflection. The input handle is always closed
// before renameTrackingFile so replacement succeeds on Windows.
func compactAndAppendRecord(path string, record Record, cutoff time.Time) (err error) {
	inFile, openErr := os.Open(path)
	if openErr != nil && !os.IsNotExist(openErr) {
		return openErr
	}
	inClosed := inFile == nil
	defer func() {
		if !inClosed {
			err = errors.Join(err, inFile.Close())
		}
	}()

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
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	writeRecord := func(rec Record, limit int) error {
		encoded.Reset()
		if err := encodeTrackingRecord(encoder, rec); err != nil {
			return err
		}
		if encoded.Len() > maxNewRecordBytes && limit > maxNewRecordBytes {
			if !isValidExpandedRecord(bytes.TrimSuffix(encoded.Bytes(), []byte("\n")), rec) {
				return errors.New("migrated tracking record cannot be read back")
			}
		}
		if encoded.Len() > limit {
			return errors.New("encoded tracking record exceeds size limit")
		}
		_, err := buffer.Write(encoded.Bytes())
		return err
	}
	sanitize := commandLabels(stableMigratedCommand)

	if inFile != nil {
		scanner := historyScanner(inFile)
		var rec Record
		var tzOff int
		var tzLoc *time.Location
		for scanner.Scan() {
			rawLine := scanner.Bytes()
			if len(rawLine)+1 > maxNewRecordBytes {
				rec = Record{}
				if err := json.Unmarshal(rawLine, &rec); err != nil || !isValidExpandedRecord(rawLine, rec) {
					continue
				}
				if !rec.Timestamp.After(cutoff) {
					continue
				}
				if _, err := buffer.Write(rawLine); err != nil {
					return err
				}
				if err := buffer.WriteByte('\n'); err != nil {
					return err
				}
				continue
			}

			line := bytes.TrimSpace(rawLine)
			if len(line) == 0 {
				continue
			}
			rec = Record{}
			if parseCanonicalRecord(line, &rec, &tzOff, &tzLoc) {
				if !rec.Timestamp.After(cutoff) {
					continue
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
				if err := writeRecord(rec, maxMigratedRecordBytes); err != nil {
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
			rec.Command = sanitize(rec.Command)
			if err := writeRecord(rec, maxMigratedRecordBytes); err != nil {
				return err
			}
		}
		if err := scanner.Err(); err != nil {
			return err
		}
		inClosed = true
		if err := inFile.Close(); err != nil {
			return err
		}
	}

	if err := writeRecord(record, maxNewRecordBytes); err != nil {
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
	if err := replaceTrackingFile(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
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
	normalize := commandLabels(func(command string) string {
		return normalizeHistoricCommand(stableMigratedCommand(command))
	})

	var summary Summary
	commandStats := make(map[string]*CommandAggregate, 16)
	var recPeriod period
	var recent []Record
	if history {
		recent = make([]Record, 0, recentLimit)
	}

	scanner := historyScanner(file)
	var rec Record
	var tzOff int
	var tzLoc *time.Location
	for scanner.Scan() {
		rawLine := scanner.Bytes()
		rec = Record{}
		if len(rawLine)+1 > maxNewRecordBytes {
			if err := json.Unmarshal(rawLine, &rec); err != nil || !isValidExpandedRecord(rawLine, rec) {
				continue
			}
		} else {
			line := bytes.TrimSpace(rawLine)
			if len(line) == 0 {
				continue
			}
			if !parseCanonicalRecord(line, &rec, &tzOff, &tzLoc) {
				if err := json.Unmarshal(line, &rec); err != nil {
					continue
				}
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
			local := rec.Timestamp.Local()
			day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.Local)
			if recPeriod.count == 0 || day.Before(recPeriod.start) {
				recPeriod.start = day
			}
			if recPeriod.count == 0 || day.After(recPeriod.end) {
				recPeriod.end = day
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
	slices.SortFunc(summary.ByCommand, func(a, b CommandAggregate) int {
		if a.SavedTokens != b.SavedTokens {
			return cmp.Compare(b.SavedTokens, a.SavedTokens)
		}
		return strings.Compare(a.Command, b.Command)
	})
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

const (
	fieldTimestamp uint16 = 1 << iota
	fieldProjectPath
	fieldCommand
	fieldMode
	fieldRawLogPath
	fieldSuccess
	fieldRawTokens
	fieldEmittedTokens
	fieldSavedTokens
	fieldFailedTasks
	fieldPassedTests
	fieldFailedTests
	fieldSavingsPct
)

// parseCanonicalRecord decodes flat JSONL Record objects without encoding/json
// reflection. Any backslash escape, control character, unknown key, duplicate
// key, or syntax anomaly returns false so the caller falls back to json.Unmarshal.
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

	var seen uint16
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
			if seen&fieldTimestamp != 0 {
				return false
			}
			seen |= fieldTimestamp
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
			if seen&fieldProjectPath != 0 {
				return false
			}
			seen |= fieldProjectPath
			val, end, ok := scanPlainJSONString(line, i)
			if !ok {
				return false
			}
			rec.ProjectPath = bytesToString(val)
			i = end
		case "command":
			if seen&fieldCommand != 0 {
				return false
			}
			seen |= fieldCommand
			val, end, ok := scanPlainJSONString(line, i)
			if !ok {
				return false
			}
			rec.Command = bytesToString(val)
			i = end
		case "mode":
			if seen&fieldMode != 0 {
				return false
			}
			seen |= fieldMode
			val, end, ok := scanPlainJSONString(line, i)
			if !ok {
				return false
			}
			rec.Mode = bytesToString(val)
			i = end
		case "raw_log_path":
			if seen&fieldRawLogPath != 0 {
				return false
			}
			seen |= fieldRawLogPath
			val, end, ok := scanPlainJSONString(line, i)
			if !ok {
				return false
			}
			rec.RawLogPath = bytesToString(val)
			i = end
		case "success":
			if seen&fieldSuccess != 0 {
				return false
			}
			seen |= fieldSuccess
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
			if seen&fieldRawTokens != 0 {
				return false
			}
			seen |= fieldRawTokens
			v, end, ok := scanJSONInt(line, i)
			if !ok {
				return false
			}
			rec.RawTokens = v
			i = end
		case "emitted_tokens":
			if seen&fieldEmittedTokens != 0 {
				return false
			}
			seen |= fieldEmittedTokens
			v, end, ok := scanJSONInt(line, i)
			if !ok {
				return false
			}
			rec.EmittedTokens = v
			i = end
		case "saved_tokens":
			if seen&fieldSavedTokens != 0 {
				return false
			}
			seen |= fieldSavedTokens
			v, end, ok := scanJSONInt(line, i)
			if !ok {
				return false
			}
			rec.SavedTokens = v
			i = end
		case "failed_tasks":
			if seen&fieldFailedTasks != 0 {
				return false
			}
			seen |= fieldFailedTasks
			v, end, ok := scanJSONInt(line, i)
			if !ok {
				return false
			}
			rec.FailedTasks = v
			i = end
		case "passed_tests":
			if seen&fieldPassedTests != 0 {
				return false
			}
			seen |= fieldPassedTests
			v, end, ok := scanJSONInt(line, i)
			if !ok {
				return false
			}
			rec.PassedTests = v
			i = end
		case "failed_tests":
			if seen&fieldFailedTests != 0 {
				return false
			}
			seen |= fieldFailedTests
			v, end, ok := scanJSONInt(line, i)
			if !ok {
				return false
			}
			rec.FailedTests = v
			i = end
		case "savings_pct":
			if seen&fieldSavingsPct != 0 {
				return false
			}
			seen |= fieldSavingsPct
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
