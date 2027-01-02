package logging

import (
	"os"
	"path/filepath"
	"time"
)

const (
	nameLayout = "2006-01-02_15-04-05.log"
	maxAge     = 30 * 24 * time.Hour
)

// FileName returns the default log file name for a run started at t.
func FileName(t time.Time) string {
	return t.Format(nameLayout)
}

// Prune deletes the default-named logs in dir started more than maxAge before now.
// Other files are kept and failures are ignored.
func Prune(dir string, now time.Time) {
	cutoff := now.Add(-maxAge)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		started, err := time.ParseInLocation(nameLayout, e.Name(), time.Local)
		if err == nil && started.Before(cutoff) {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}
