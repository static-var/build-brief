package tracking

import (
	"os"
	"testing"
	"time"
)

func TestRecordRunWhileReportCloses(t *testing.T) {
	setTrackingEnv(t)
	record := Record{Timestamp: time.Now(), Command: "gradle test"}
	if err := RecordRun(record); err != nil {
		t.Fatal(err)
	}
	path, err := dbPath()
	if err != nil {
		t.Fatal(err)
	}
	reader, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	rename := renameTrackingFile
	t.Cleanup(func() { renameTrackingFile = rename })
	renameTrackingFile = func(from, to string) error {
		err := rename(from, to)
		// Finish the overlapping report as soon as replacement starts.
		reader.Close()
		return err
	}
	if err := RecordRun(record); err != nil {
		t.Fatal(err)
	}
	if report, err := LoadReport("", true); err != nil || report.Summary.TotalCommands != 2 {
		t.Fatalf("saved %d records, err %v", report.Summary.TotalCommands, err)
	}
}
