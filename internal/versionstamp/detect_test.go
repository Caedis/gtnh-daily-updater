package versionstamp

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDetect(t *testing.T) {
	daily := BuildID{Mode: "daily", Count: 933, Date: "2027-01-02"}
	tests := []struct {
		name    string
		files   map[string]string
		want    BuildID
		ok, bad bool
	}{
		{"client", map[string]string{
			mainMenuPath:   "GTNH 2.10.x (Daily 933) (2027-01-02)",
			dreamcraftPath: "general {\r\n    S:ModPackVersion=2.10.x (Daily 933) - 2027-01-02\r\n}\r\n",
			coreModPath:    "displayedModpackVersion=2.10.x (Daily 933) - 2027-01-02\n",
		}, daily, true, false},
		{"latest experimental", map[string]string{
			coreModPath: "displayedModpackVersion=2.9.x (Experimental 144+) - 2026-12-20\n",
		}, BuildID{"experimental", 144, "2026-12-20", true}, true, false},
		{"stable", map[string]string{dreamcraftPath: "S:ModPackVersion=2.8.4\n"}, BuildID{}, false, false},
		{"unstamped", nil, BuildID{}, false, false},
		{"conflict", map[string]string{
			mainMenuPath: "GTNH 2.10.x (Daily 933) (2027-01-02)",
			coreModPath:  "displayedModpackVersion=2.10.x (Daily 931) - 2027-01-01\n",
		}, BuildID{}, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for rel, content := range tt.files {
				path := filepath.Join(dir, filepath.FromSlash(rel))
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			got, ok, err := Detect(dir)
			if got != tt.want || ok != tt.ok || (err != nil) != tt.bad {
				t.Fatalf("Detect() = %v, %v, %v", got, ok, err)
			}
		})
	}
}

func TestSetInstanceName(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, instanceCfg)
	if err := os.WriteFile(path, []byte("name=GTNH 2.10.x (Daily 933) - 2027-01-02\nnotes=\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := SetInstanceName(dir, `GTNH Base #1 \o/`); err != nil {
		t.Fatal(err)
	}
	// A later update must keep the name even though it starts with the pack prefix.
	if _, err := Apply(dir, dir, Build("2.10.0", "daily", 934, "2027-01-03", false)); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if want := `name=GTNH Base \#1 \\o/` + "\nnotes=\n"; err != nil || string(got) != want {
		t.Fatalf("got %q, %v; want %q", got, err, want)
	}
}
