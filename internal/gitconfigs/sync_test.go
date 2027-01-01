package gitconfigs

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSyncTrackedChanges(t *testing.T) {
	game, repo := t.TempDir(), t.TempDir()
	stamp := time.Unix(1600000000, 0)
	prefix := strings.Repeat("x", 32768)
	for _, dir := range []string{game, repo} {
		writeFile(t, filepath.Join(dir, "config", "unchanged"), "keep")
		content := "old"
		if dir == game {
			content = "new"
		}
		path := filepath.Join(dir, "config", "changed")
		writeFile(t, path, prefix+content)
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	keep := filepath.Join(repo, "config", "unchanged")
	if err := os.Chtimes(keep, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(repo, "config/removed/file"), "old")
	writeFile(t, filepath.Join(repo, "config/folder"), "old")
	writeFile(t, filepath.Join(game, "config/folder/new"), "added")
	writeFile(t, filepath.Join(repo, "config/file/child"), "old")
	writeFile(t, filepath.Join(game, "config/file"), "replacement")
	writeFile(t, filepath.Join(repo, "journeymap/data/map"), "pack")
	writeFile(t, filepath.Join(game, "journeymap/data/map"), "player")
	writeFile(t, filepath.Join(repo, "servers.json"), "old")
	for i := 0; i < 2; i++ {
		if err := copyTrackedItemsToRepo(game, repo, "client"); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(keep)
		if err != nil || !info.ModTime().Equal(stamp) {
			t.Fatalf("unchanged file rewritten or missing: %v", err)
		}
		for path, want := range map[string]string{"config/changed": prefix + "new", "config/folder/new": "added", "config/file": "replacement", "journeymap/data/map": "pack"} {
			if got, err := os.ReadFile(filepath.Join(repo, path)); err != nil || string(got) != want {
				t.Errorf("wrong contents for %s: %v", path, err)
			}
		}
		for _, path := range []string{"config/removed", "servers.json"} {
			if _, err := os.Stat(filepath.Join(repo, path)); !os.IsNotExist(err) {
				t.Errorf("%s should be gone: %v", path, err)
			}
		}
	}
}

func TestSnapshotSameSizeAndTime(t *testing.T) {
	if !IsGitAvailable() {
		t.Skip("requires git")
	}
	game, repo := setupStampRepo(t)
	path := filepath.Join(game, "config", "example.cfg")
	stamp := time.Unix(1600000000, 0)
	for _, content := range []string{"old", "new"} {
		writeFile(t, path, content)
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		if err := Snapshot(t.Context(), game, "client", ""); err != nil {
			t.Fatal(err)
		}
		got, err := runGitOutput(t.Context(), repo, "show", "HEAD:config/example.cfg")
		if err != nil || strings.TrimSpace(got) != content {
			t.Fatalf("git stored %q, want %q: %v", got, content, err)
		}
	}
}

func TestParallelSyncNestedFiles(t *testing.T) {
	game, repo := t.TempDir(), t.TempDir()
	expected := make(map[string]string)
	for i := range syncWorkers * 8 {
		rel := fmt.Sprintf("config/group-%d/sub/%d.cfg", i%syncWorkers, i)
		content := strings.Repeat(string(rune('A'+i%26)), 33000) + rel
		expected[rel] = content
		writeFile(t, filepath.Join(game, rel), content)
		if i%3 == 0 {
			continue
		}
		if i%3 == 1 {
			content = content[:len(content)-1] + "!"
		}
		writeFile(t, filepath.Join(repo, rel), content)
	}
	if err := copyTrackedItemsToRepo(game, repo, "client"); err != nil {
		t.Fatal(err)
	}
	for rel, want := range expected {
		got, err := os.ReadFile(filepath.Join(repo, rel))
		if err != nil || string(got) != want {
			t.Errorf("unexpected contents for %s: %v", rel, err)
		}
	}
}

func TestSyncReadOnlyFileChanged(t *testing.T) {
	game, repo := t.TempDir(), t.TempDir()
	src, dst := filepath.Join(game, "config", "foo.cfg"), filepath.Join(repo, "config", "foo.cfg")
	// Same-size and different-size edits.
	for _, content := range []string{"old", "new", "longer"} {
		if err := os.RemoveAll(src); err != nil {
			t.Fatal(err)
		}
		writeFile(t, src, content)
		if err := os.Chmod(src, 0o444); err != nil {
			t.Fatal(err)
		}
		if err := copyTrackedItemsToRepo(game, repo, "client"); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(dst); err != nil || string(got) != content {
			t.Fatalf("got %q, want %q: %v", got, content, err)
		}
	}
}

func TestSyncSymlinkedServersJSON(t *testing.T) {
	game, repo := t.TempDir(), t.TempDir()
	shared := filepath.Join(t.TempDir(), "shared.json")
	writeFile(t, shared, "old")
	if err := os.Symlink(shared, filepath.Join(game, "servers.json")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	dst := filepath.Join(repo, "servers.json")
	for _, content := range []string{"old", "changed"} {
		writeFile(t, shared, content)
		if err := copyTrackedItemsToRepo(game, repo, "client"); err != nil {
			t.Fatal(err)
		}
		info, err := os.Lstat(dst)
		if err != nil || !info.Mode().IsRegular() {
			t.Fatalf("servers.json not stored as a regular file: %v", err)
		}
		if got, err := os.ReadFile(dst); err != nil || string(got) != content {
			t.Fatalf("got %q, want %q: %v", got, content, err)
		}
	}
	// A dangling link counts as deleted.
	if err := os.Remove(shared); err != nil {
		t.Fatal(err)
	}
	if err := copyTrackedItemsToRepo(game, repo, "client"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(dst); !os.IsNotExist(err) {
		t.Fatalf("servers.json should be gone: %v", err)
	}
}
