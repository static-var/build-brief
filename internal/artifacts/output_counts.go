package artifacts

import (
	"io/fs"
	"path/filepath"
	"strings"
	"time"

	"build-brief/internal/fsutil"
)

func captureMatchingFiles(rootDir, projectDir string, retainer *snapshotEntryRetainer, classOnly bool) {
	prefix := relativeArtifactPath(projectDir, rootDir) + "/"
	fsutil.WalkFiles(rootDir, func(rel string, info fs.FileInfo) {
		if classOnly && !strings.EqualFold(filepath.Ext(info.Name()), ".class") {
			return
		}
		retainer.retain(prefix+rel, SnapshotEntry{ModTimeUnixNano: info.ModTime().UnixNano(), SizeBytes: info.Size()})
	})
}

func (c *artifactCollector) countChangedFiles(rootDir string, threshold time.Time, useSnapshot, snapshotTruncated bool, beforeEntries map[string]SnapshotEntry, classOnly bool) int {
	prefix := relativeArtifactPath(c.projectDir, rootDir) + "/"
	count := 0
	check := func(rel string, info fs.FileInfo) {
		if classOnly && !strings.EqualFold(filepath.Ext(info.Name()), ".class") {
			return
		}
		state := SnapshotEntry{ModTimeUnixNano: info.ModTime().UnixNano(), SizeBytes: info.Size()}
		if shouldReportState(prefix+rel, state, threshold, useSnapshot, snapshotTruncated, beforeEntries) {
			count++
		}
	}
	if c.hintRoot != nil {
		c.walkOutputFiles(rootDir, check)
		return count
	}
	fsutil.WalkFiles(rootDir, check)
	return count
}
