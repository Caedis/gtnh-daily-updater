package updater

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/caedis/gtnh-daily-updater/internal/config"
	"github.com/caedis/gtnh-daily-updater/internal/github"
)

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, content := range files {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate}
		h.SetMode(0o644)
		if strings.HasSuffix(name, ".sh") {
			h.SetMode(0o755)
		}
		f, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestUnpackDaily(t *testing.T) {
	client := zipOf(t, map[string]string{"GT New Horizons daily/instance.cfg": "name=GTNH", "GT New Horizons daily/.minecraft/mods/a.jar": "a"})
	server := zipOf(t, map[string]string{"mods/a.jar": "a", "startserver.sh": "#!/bin/sh"})
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	old := dailyReleasesURL
	dailyReleasesURL = srv.URL + "/releases"
	defer func() { dailyReleasesURL = old }()

	asset := func(name string, data []byte) github.ReleaseAsset {
		mux.HandleFunc("/"+name, func(w http.ResponseWriter, r *http.Request) { w.Write(data) })
		return github.ReleaseAsset{Name: name, BrowserDownloadURL: srv.URL + "/" + name, Digest: fmt.Sprintf("sha256:%x", sha256.Sum256(data))}
	}
	releases := []github.Release{
		{TagName: "daily-2027-01-01+999", Assets: nil}, // still uploading
		{TagName: "daily-2026-12-31+99", Assets: []github.ReleaseAsset{{Name: "GTNH-old-server-java8.zip"}}},
		{TagName: "daily-2027-01-01+100", Assets: []github.ReleaseAsset{
			asset("GTNH-new-mmcprism-java17-26.zip", client),
			asset("GTNH-new-server-java8.zip", server),
		}},
	}
	mux.HandleFunc("/releases", func(w http.ResponseWriter, r *http.Request) { json.NewEncoder(w).Encode(releases) })

	dir := filepath.Join(t.TempDir(), "new")
	if err := unpackDaily(context.Background(), InstallOptions{InstanceDir: dir, Side: "client"}); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"instance.cfg", ".minecraft/mods/a.jar"} {
		if _, err := os.Stat(filepath.Join(dir, rel)); err != nil {
			t.Error(err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, installStagingDir)); !os.IsNotExist(err) {
		t.Errorf("staging directory left behind: %v", err)
	}
	if err := unpackDaily(context.Background(), InstallOptions{InstanceDir: dir, Side: "client"}); err == nil {
		t.Error("expected an error for a non-empty directory")
	}

	// Leftovers of an interrupted install are replaced.
	dir = t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, installStagingDir, "files", "junk"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := unpackDaily(context.Background(), InstallOptions{InstanceDir: dir, Side: "server", Java8: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "junk")); !os.IsNotExist(err) {
		t.Errorf("stale staging files installed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "startserver.sh")); err != nil {
		t.Error(err)
	}
}

func TestFindDailyAsset(t *testing.T) {
	var releases []github.Release
	for _, n := range []string{"933", "931", "93"} {
		releases = append(releases, github.Release{TagName: "daily-2027-01-01+" + n, Assets: []github.ReleaseAsset{{Name: n + "-server-java8.zip"}}})
	}
	for daily, want := range map[int]string{0: "933", 931: "931", 93: "93", 932: ""} {
		got := ""
		if a := findDailyAsset(releases, "server", true, daily); a != nil {
			got = strings.TrimSuffix(a.Name, "-server-java8.zip")
		}
		if got != want {
			t.Errorf("daily %d: got %q, want %q", daily, got, want)
		}
	}
}

func TestDetectConfigVersion(t *testing.T) {
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	oldBuilds, oldCommits, oldRaw := dailyBuildsURL, manifestCommitsURL, manifestRawURL
	dailyBuildsURL, manifestCommitsURL, manifestRawURL = srv.URL+"/builds", srv.URL+"/commits", srv.URL+"/raw"
	defer func() { dailyBuildsURL, manifestCommitsURL, manifestRawURL = oldBuilds, oldCommits, oldRaw }()

	mux.HandleFunc("/builds/daily-2027-01-02+933/gtnh-daily-2027-01-02+933-manifest.json.zip", func(w http.ResponseWriter, r *http.Request) {
		w.Write(zipOf(t, map[string]string{"daily.json": `{"config":"from-release"}`}))
	})
	mux.HandleFunc("/commits", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"sha":"x","commit":{"message":"bump to 925"}},
			{"sha":"c","commit":{"message":"Accept daily 2026-12-30+926"}},
			{"sha":"b","commit":{"message":"Upload daily changelog from daily 924 to 925\n\nbody"}}]`)
	})
	mux.HandleFunc("/raw/b/releases/manifests/daily.json", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"config":"from-history-b"}`) })
	mux.HandleFunc("/raw/c/releases/manifests/daily.json", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"config":"from-history-c"}`) })

	state := &config.LocalState{ConfigVersion: "from-state", DisplayVersion: "2.10.x (Daily 930) - 2026-12-31"}
	tests := []struct {
		name, stamp string
		state       *config.LocalState
		want        string // empty means an error
	}{
		{"release", "2.10.x (Daily 933) - 2027-01-02", nil, "from-release"},
		{"pruned, old commit style", "2.10.x (Daily 925) - 2026-12-30", nil, "from-history-b"},
		{"pruned, new commit style", "2.10.x (Daily 926) - 2026-12-30", nil, "from-history-c"},
		{"unknown build", "2.10.x (Daily 92) - 2026-12-30", nil, ""},
		{"latest without state", "2.10.x (Daily 933+) - 2027-01-02", nil, ""},
		{"stable", "2.8.4", nil, ""},
		{"stamp behind state", "2.10.x (Daily 925) - 2026-12-30", state, "from-state"},
		{"stamp ahead of state", "2.10.x (Daily 933) - 2027-01-02", state, "from-release"},
		{"no stamp, known state", "2.8.4", state, "from-state"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "config", "DreamCoreMod.properties")
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("displayedModpackVersion="+tt.stamp+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			got, mode, err := detectConfigVersion(context.Background(), dir, tt.state, "")
			if got != tt.want || (err != nil) != (tt.want == "") {
				t.Fatalf("got %q, %v; want %q", got, err, tt.want)
			}
			if err == nil && mode != "daily" {
				t.Errorf("mode = %q", mode)
			}
		})
	}
}
