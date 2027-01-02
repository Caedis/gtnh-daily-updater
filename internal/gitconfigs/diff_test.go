package gitconfigs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiff(t *testing.T) {
	gameDir := t.TempDir()
	repoDir := ConfigRepoDir(gameDir)
	files := []string{"config/GregTech/a.cfg", "journeymap/b.cfg", "servers.json"}
	write := func(body string) {
		for _, name := range files {
			path := filepath.Join(repoDir, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	git := func(args ...string) {
		if err := runGit(t.Context(), repoDir, args...); err != nil {
			t.Fatal(err)
		}
	}
	write("pack\n")
	git("init", "-q", "-b", LocalBranch)
	git("config", "user.name", GitUserName)
	git("config", "user.email", GitUserEmail)
	git("config", "commit.gpgsign", "false")
	git("add", "-A")
	git("commit", "-q", "-m", "pack")
	git("tag", "--no-sign", "cfg-1")
	write("mine\n")
	git("commit", "-q", "-am", "mine")

	for _, tt := range []struct {
		path string
		want []string // files in the diff
	}{
		{"", files},
		{"config/GregTech/a.cfg", files[:1]},
		{"GregTech/a.cfg", files[:1]},
		{"config", files[:1]},
		{"journeymap/b.cfg", files[1:2]},
		{"journeymap", files[1:2]},
		{"servers.json", files[2:]},
		{"missing.cfg", nil},
	} {
		out, err := Diff(t.Context(), gameDir, "cfg-1", tt.path, true)
		if err != nil {
			t.Errorf("Diff(%q): %v", tt.path, err)
			continue
		}
		var got []string
		for _, name := range files {
			if strings.Contains(out, "+++ b/"+name) {
				got = append(got, name)
			}
		}
		if strings.Join(got, " ") != strings.Join(tt.want, " ") {
			t.Errorf("Diff(%q) has %v, want %v", tt.path, got, tt.want)
		}
	}

	stat, err := Diff(t.Context(), gameDir, "cfg-1", "", false)
	if err != nil || !strings.Contains(stat, "3 files changed") || strings.Contains(stat, "+++") {
		t.Errorf("summary = %q, %v", stat, err)
	}
	if _, err := Diff(t.Context(), gameDir, "no-such-tag", "", false); err == nil {
		t.Error("unknown version: want an error")
	}
}
