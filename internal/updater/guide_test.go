package updater

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/caedis/gtnh-daily-updater/internal/assets"
	"github.com/caedis/gtnh-daily-updater/internal/config"
	"github.com/caedis/gtnh-daily-updater/internal/manifest"
)

// TestMain keeps Run tests off the network; guide and quest tests set their own URLs.
func TestMain(m *testing.M) {
	guideReleaseURL = ":" // fails to parse
	packReleaseURL = ":"
	os.Exit(m.Run())
}

func enableGuideLookup(t *testing.T) {
	t.Helper()
	old := guideReleaseURL
	guideReleaseURL = "https://api.github.com/repos/GTNewHorizons/GTNH-Guide-Pack/releases/latest"
	t.Cleanup(func() { guideReleaseURL = old })
}

func TestRunRepairsDefaultGuide(t *testing.T) {
	const tag = "2.10.0-nightly-2026-11-24"
	const latestPath = "/repos/GTNewHorizons/GTNH-Guide-Pack/releases/latest"
	const assetPath = "/GTNewHorizons/GTNH-Guide-Pack/releases/download/"
	guide := guideTestZIP(t, "ae2_mechanics/bytes_and_types.md", []byte("page"))
	newGuide := guideTestZIP(t, "ae2_mechanics/bytes_and_types.md", []byte("updated page"))
	for _, tc := range []struct {
		name, side, mode      string
		dryRun, force, latest bool
		deleteAfterFirstRun   bool
		changeRelease         bool
		missingAsset          bool
		badDigest             bool
		configVersion         string
		manifestVersion       string
		metadata              string
		knownDigest           bool
		wantWarning           bool
		old                   []byte
		body                  []byte
		status, requests      int
		failFirst             bool
		runs                  int
		want                  []byte
	}{
		{name: "replace stale", old: []byte("old guide"), body: guide, requests: 1, want: guide},
		{name: "restore missing", body: guide, requests: 1, want: guide},
		{name: "restore after deletion", body: guide, requests: 2, want: guide, deleteAfterFirstRun: true},
		{name: "changed latest on same pack", body: guide, requests: 2, want: guide, changeRelease: true},
		{name: "experimental", mode: manifest.ModeExperimental, body: guide, requests: 1, want: guide},
		{name: "incompatible experimental", mode: manifest.ModeExperimental, configVersion: "2.9.0-nightly-2026-06-14", old: []byte("old guide"), want: []byte("old guide")},
		{name: "pack line changes without config repo", configVersion: "2.9.0", manifestVersion: tag, body: guide, requests: 1, want: guide},
		{name: "missing compatibility", metadata: "{}", old: []byte("old guide"), want: []byte("old guide"), wantWarning: true},
		{name: "invalid compatibility", metadata: `{"pack_game_version":"invalid"}`, old: []byte("old guide"), want: []byte("old guide"), wantWarning: true},
		{name: "matching local digest without state", old: guide, want: guide, knownDigest: true},
		{name: "latest", mode: manifest.ModeExperimental, latest: true, body: guide, requests: 1, want: guide},
		{name: "force", force: true, body: guide, requests: 2, want: guide},
		{name: "retry", failFirst: true, body: guide, requests: 2, want: guide},
		{name: "cached download", knownDigest: true, force: true, body: guide, requests: 1, want: guide},
		{name: "server", side: "server"},
		{name: "dry run", dryRun: true, old: []byte("old guide"), want: []byte("old guide")},
		{name: "unavailable", status: http.StatusNotFound, runs: 1, requests: 3, old: []byte("old guide"), want: []byte("old guide"), wantWarning: true},
		{name: "missing asset", missingAsset: true, old: []byte("old guide"), want: []byte("old guide"), wantWarning: true},
		{name: "invalid ZIP", body: []byte("broken"), requests: 2, old: []byte("old guide"), want: []byte("old guide"), wantWarning: true},
		{name: "digest mismatch", body: guide, badDigest: true, runs: 1, requests: 3, old: []byte("old guide"), want: []byte("old guide"), wantWarning: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			var latestRequests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.latest && r.URL.Path == "/repos/GTNewHorizons/GT-New-Horizons-Modpack/releases" {
					_, _ = w.Write([]byte(`[{"tag_name":"` + tag + `"}]`))
					return
				}
				if r.URL.Path == latestPath {
					version := "0.1.30"
					if latestRequests.Add(1) == 2 && tc.changeRelease {
						version = "0.1.26.2"
					}
					asset := "GTNH-Guide-Pack-" + version + ".zip"
					var releaseAssets []map[string]string
					if !tc.missingAsset {
						entry := map[string]string{"name": asset, "browser_download_url": "https://github.com" + assetPath + version + "/" + asset}
						if tc.badDigest {
							entry["digest"] = "sha256:" + strings.Repeat("0", 64)
						}
						if tc.knownDigest {
							entry["digest"] = fmt.Sprintf("sha256:%x", sha256.Sum256(guide))
						}
						releaseAssets = append(releaseAssets, entry)
						releaseAssets = append(releaseAssets, map[string]string{
							"name": "gtnh-pack-update.json", "browser_download_url": "https://github.com" + assetPath + version + "/gtnh-pack-update.json",
						})
					}
					writeJSON(t, w, map[string]any{"tag_name": version, "assets": releaseAssets})
					return
				}
				if strings.HasPrefix(r.URL.Path, assetPath) && strings.HasSuffix(r.URL.Path, "/gtnh-pack-update.json") {
					metadata := tc.metadata
					if metadata == "" {
						metadata = `{"pack_game_version":"2.10.X"}`
					}
					_, _ = w.Write([]byte(metadata))
					return
				}
				if r.URL.Path == assetPath+"0.1.26.2/GTNH-Guide-Pack-0.1.26.2.zip" && tc.changeRelease {
					requests.Add(1)
					_, _ = w.Write(newGuide)
					return
				}
				if r.URL.Path != assetPath+"0.1.30/GTNH-Guide-Pack-0.1.30.zip" {
					t.Errorf("unexpected request: %s", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
					return
				}
				if requests.Add(1) == 1 && tc.failFirst {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				if tc.status != 0 {
					w.WriteHeader(tc.status)
					return
				}
				_, _ = w.Write(tc.body)
			}))
			defer server.Close()
			defer rewriteAllHTTPClients(t, server)()
			enableGuideLookup(t)

			instance := t.TempDir()
			gameDir := filepath.Join(instance, ".minecraft")
			if err := os.MkdirAll(filepath.Join(gameDir, "mods"), 0755); err != nil {
				t.Fatal(err)
			}
			side, mode := tc.side, tc.mode
			if side == "" {
				side = "client"
			}
			if mode == "" {
				mode = manifest.ModeDaily
			}
			configVersion := tc.configVersion
			if configVersion == "" {
				configVersion = tag
			}
			state := config.LocalState{Side: side, Mode: mode, ConfigVersion: configVersion}
			if err := state.Save(instance); err != nil {
				t.Fatal(err)
			}
			dest := filepath.Join(gameDir, "config", "guidenh", "DefaultGuide.zip")
			if tc.old != nil {
				if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(dest, tc.old, 0644); err != nil {
					t.Fatal(err)
				}
			}
			manifestTag := configVersion
			if tc.manifestVersion != "" {
				manifestTag = tc.manifestVersion
			}
			if tc.latest {
				manifestTag = "2.10.0-nightly-2026-11-23"
			}
			opts := Options{
				InstanceDir: instance, NoVersionStamp: true, DryRun: tc.dryRun, Force: tc.force, Latest: tc.latest,
				Shared: &SharedData{Mode: mode, Manifest: &manifest.DailyManifest{Config: manifestTag}, AssetsDB: &assets.AssetsDB{}},
			}
			opts.CacheDir = t.TempDir()
			runs := 2
			if tc.runs != 0 {
				runs = tc.runs
			}
			for run := range runs {
				// A fresh SharedData makes every run look up the release.
				shared := *opts.Shared
				shared.guide = nil
				opts.Shared = &shared
				result, err := Run(context.Background(), opts)
				if err != nil {
					t.Fatal(err)
				}
				var warning error
				for _, err := range result.Warnings {
					if strings.Contains(err.Error(), "DefaultGuide.zip") {
						warning = err
					}
				}
				if (warning != nil) != tc.wantWarning {
					t.Fatalf("guide warning = %v, want warning %v", warning, tc.wantWarning)
				}
				if warn := warning; warn != nil && !strings.Contains(warn.Error(), "DefaultGuide.zip (0.1.30)") {
					t.Fatalf("warning lacks release context: %v", warn)
				}
				got, err := os.ReadFile(dest)
				if tc.want == nil && os.IsNotExist(err) {
					continue
				}
				want := tc.want
				if run == 1 && tc.changeRelease {
					want = newGuide
				}
				if err != nil || !bytes.Equal(got, want) {
					t.Fatalf("DefaultGuide.zip = %d bytes, %v; want %d bytes", len(got), err, len(want))
				}
				if run == 0 && tc.deleteAfterFirstRun {
					if err := os.Remove(dest); err != nil {
						t.Fatal(err)
					}
				}
			}
			if got := int(requests.Load()); got != tc.requests {
				t.Errorf("download requests = %d, want %d", got, tc.requests)
			}
			wantLatestRequests := int32(runs)
			if tc.side == "server" || tc.dryRun {
				wantLatestRequests = 0
			}
			if got := latestRequests.Load(); got != wantLatestRequests {
				t.Errorf("latest release requests = %d, want %d", got, wantLatestRequests)
			}
		})
	}
}

func TestLatestGuideReusesSharedLookup(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		requests.Add(1)
		if strings.HasSuffix(r.URL.Path, ".json") {
			_, _ = w.Write([]byte(`{"pack_game_version":"2.10.X"}`))
			return
		}
		writeJSON(t, w, map[string]any{"tag_name": "1", "assets": []map[string]string{
			{"name": "GTNH-Guide-Pack-1.zip", "browser_download_url": "https://github.com/guide.zip"},
			{"name": "gtnh-pack-update.json", "browser_download_url": "https://github.com/gtnh-pack-update.json"},
		}})
	}))
	defer server.Close()
	defer rewriteAllHTTPClients(t, server)()
	enableGuideLookup(t)

	shared := &SharedData{}
	for range 2 {
		guide, err := latestGuide(t.Context(), "expired", shared)
		if err != nil || guide.tag != "1" || guide.gameVersion != "2.10.X" {
			t.Fatalf("latestGuide = %+v, %v", guide, err)
		}
	}
	if got := requests.Load(); got != 2 {
		t.Errorf("requests = %d, want 2 (release and metadata once)", got)
	}
}

func guideTestZIP(t *testing.T, name string, body []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	entry, err := writer.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
