package logging

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestPrune(t *testing.T) {
	dir := t.TempDir()
	cutoff := time.Date(2026, 6, 15, 12, 0, 0, 0, time.Local)
	now := cutoff.Add(maxAge)
	for _, name := range []string{
		"2026-06-15_11-59-59.log", // only this one is old
		"2026-06-15_12-00-00.log",
		"2026-07-01_00-00-00.log",
		"2020-01-01_00-00-00.log.bak",
		"main.log",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	Prune(dir, now)
	Prune(filepath.Join(dir, "missing"), now)

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	want := []string{"2020-01-01_00-00-00.log.bak", "2026-06-15_12-00-00.log", "2026-07-01_00-00-00.log", "main.log"}
	if !slices.Equal(got, want) {
		t.Errorf("remaining logs = %v, want %v", got, want)
	}
}
