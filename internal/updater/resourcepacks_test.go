package updater

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/caedis/gtnh-daily-updater/internal/config"
)

func resourcePackZIP(t *testing.T, description, version, gameVersion, repo string) []byte {
	t.Helper()
	return guideTestZIP(t, "pack.mcmeta", fmt.Appendf(nil, "\ufeff"+`{"pack":{"description":%q},"gtnh_resource_pack_updater":{
		"schema":1,"pack_name":"Ores","pack_version":%q,"pack_game_version":%q,
		"source":{"type":"github_releases","owner":"Author","repo":%q}}}`, description, version, gameVersion, repo))
}

func TestRefreshResourcePacks(t *testing.T) {
	type release struct {
		version, gameVersion string
		draft                bool
		zips                 map[string][]byte
	}
	pack := func(desc, version, game string) []byte { return resourcePackZIP(t, desc, version, game, "Ores") }
	old := pack("Ores v1.9 - Modernity", "1.9", "2.9.X")
	modernity := pack("Ores v1.10 - Modernity", "1.10", "2.9.X;2.10.X")
	variants := map[string][]byte{"Ores.zip": pack("Ores v1.10", "1.10", "2.9.X;2.10.X"), "Ores-M.zip": modernity}
	plain := guideTestZIP(t, "pack.mcmeta", []byte(`{"pack":{"description":"plain"}}`))

	for _, tc := range []struct {
		name, side string
		disabled   bool
		installed  []byte
		releases   []release // oldest first
		want       []byte    // nil means unchanged
		wantName   string
		wantErr    string
	}{
		{name: "picks installed variant", installed: old, releases: []release{{version: "1.10", gameVersion: "2.9.X;2.10.X", zips: variants}}, want: modernity, wantName: "Ores-M.zip"},
		{name: "single ZIP", installed: old, releases: []release{{version: "1.10", gameVersion: "2.10.X", zips: map[string][]byte{"a.zip": modernity}}}, want: modernity, wantName: "a.zip"},
		{name: "same filename", installed: old, releases: []release{{version: "1.10", gameVersion: "2.10.X", zips: map[string][]byte{"renamed.zip": modernity}}}, want: modernity},
		{name: "skips other GTNH versions and drafts", installed: old, releases: []release{
			{version: "1.10", gameVersion: "2.10.X", zips: variants},
			{version: "1.11", gameVersion: "2.9.X"},
			{version: "1.12", gameVersion: "2.10.X", draft: true},
		}, want: modernity, wantName: "Ores-M.zip"},
		{name: "re-upload adds GTNH version", installed: pack("Ores v1.10 - Modernity", "1.10", "2.9.X"), releases: []release{{version: "1.10", gameVersion: "2.9.X;2.10.X", zips: variants}}, want: modernity, wantName: "Ores-M.zip"},
		{name: "up to date", installed: modernity, releases: []release{{version: "1.10", gameVersion: "2.10.X"}}},
		{name: "newer installed", installed: modernity, releases: []release{{version: "1.9", gameVersion: "2.10.X"}}},
		{name: "no compatible release", installed: old, releases: []release{{version: "1.10", gameVersion: "2.9.X"}}},
		{name: "ambiguous variant", installed: pack("Ores 32x v1.9", "1.9", "2.10.X"), releases: []release{{version: "1.10", gameVersion: "2.10.X", zips: variants}}, wantErr: "0 of 2 ZIPs match"},
		{name: "stale ZIP in release", installed: old, releases: []release{{version: "1.10", gameVersion: "2.10.X", zips: map[string][]byte{"a.zip": old}}}, wantErr: "does not match release version"},
		{name: "invalid repository", installed: resourcePackZIP(t, "Ores", "1.9", "2.10.X", "../../user"), wantErr: "invalid GitHub repository"},
		{name: "flag off", disabled: true, installed: old, releases: []release{{version: "1.10", gameVersion: "2.10.X", zips: variants}}},
		{name: "server", side: "server", installed: old},
		{name: "no updater section", installed: plain},
		{name: "not a ZIP", installed: []byte("broken")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			var list []map[string]any
			for i, rel := range tc.releases {
				base := fmt.Sprintf("/dl/%d/", i)
				assets := []map[string]string{{"name": packUpdateAsset, "browser_download_url": "https://github.com" + base + packUpdateAsset}}
				mux.HandleFunc(base+packUpdateAsset, func(w http.ResponseWriter, r *http.Request) {
					writeJSON(t, w, map[string]any{"schema": 1, "pack_version": rel.version, "pack_game_version": rel.gameVersion})
				})
				for name, body := range rel.zips {
					assets = append(assets, map[string]string{"name": name, "browser_download_url": "https://github.com" + base + name})
					mux.HandleFunc(base+name, func(w http.ResponseWriter, r *http.Request) {
						http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(body))
					})
				}
				list = append(list, map[string]any{
					"tag_name": rel.version, "draft": rel.draft, "prerelease": true, "assets": assets,
					"published_at": time.Date(2026, 1, 1+i, 0, 0, 0, 0, time.UTC),
				})
			}
			mux.HandleFunc("/repos/Author/Ores/releases", func(w http.ResponseWriter, r *http.Request) { writeJSON(t, w, list) })
			server := httptest.NewServer(mux)
			defer server.Close()
			defer rewriteAllHTTPClients(t, server)()

			gameDir := t.TempDir()
			path := filepath.Join(gameDir, "resourcepacks", "renamed.zip")
			if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, tc.installed, 0644); err != nil {
				t.Fatal(err)
			}
			side := tc.side
			if side == "" {
				side = "client"
			}
			errs := refreshResourcePacks(context.Background(), Options{NoCache: true, ResourcePacks: !tc.disabled}, gameDir, side, "2.10.0-nightly-2026-12-31")
			if tc.wantErr == "" && len(errs) != 0 || tc.wantErr != "" && (len(errs) != 1 || !strings.Contains(errs[0].Error(), tc.wantErr)) {
				t.Fatalf("errors = %v, want %q", errs, tc.wantErr)
			}
			want := tc.want
			if want == nil {
				want = tc.installed
			}
			if tc.wantName != "" {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatalf("old pack still exists: %v", err)
				}
				path = filepath.Join(filepath.Dir(path), tc.wantName)
			}
			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, want) {
				t.Fatalf("pack = %d bytes, %v; want %d bytes", len(got), err, len(want))
			}
		})
	}
}

func TestUpdateResourcePacksRejectsServer(t *testing.T) {
	instance := t.TempDir()
	state := config.LocalState{Side: "server", ConfigVersion: "2.10.0"}
	if err := state.Save(instance); err != nil {
		t.Fatal(err)
	}
	if err := UpdateResourcePacks(context.Background(), Options{InstanceDir: instance}); err == nil || !strings.Contains(err.Error(), "only supported on client") {
		t.Fatalf("error = %v", err)
	}
}

func TestReplacePack(t *testing.T) {
	for _, tc := range []struct {
		name, options, wantOptions string
		existing                   string
		wantErr                    bool
	}{
		{name: "enabled", options: "a:1\r\nresourcePacks:[\"x.zip\",\"It\\u0027s \xa7.zip\",\"old.zip\"]\r\nb:2\r\n", wantOptions: "a:1\r\nresourcePacks:[\"x.zip\",\"It\\u0027s \xa7.zip\",\"new.zip\"]\r\nb:2\r\n"},
		{name: "not enabled", options: "resourcePacks:[\"x.zip\"]\n", wantOptions: "resourcePacks:[\"x.zip\"]\n"},
		{name: "both enabled", existing: "data", options: "resourcePacks:[\"old.zip\",\"new.zip\"]", wantOptions: "resourcePacks:[\"new.zip\"]"},
		{name: "no options.txt"},
		{name: "name taken", existing: "other", options: "resourcePacks:[\"old.zip\"]", wantOptions: "resourcePacks:[\"old.zip\"]", wantErr: true},
		{name: "invalid list", options: "resourcePacks:[", wantOptions: "resourcePacks:[", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			old, options := filepath.Join(dir, "old.zip"), filepath.Join(dir, "options.txt")
			files := map[string]string{old: "old"}
			if tc.options != "" {
				files[options] = tc.options
			}
			if tc.existing != "" {
				files[filepath.Join(dir, "new.zip")] = tc.existing
			}
			for path, body := range files {
				if err := os.WriteFile(path, []byte(body), 0644); err != nil {
					t.Fatal(err)
				}
			}
			if err := replacePack(dir, old, "new.zip", []byte("data")); (err != nil) != tc.wantErr {
				t.Fatalf("error = %v, want error %v", err, tc.wantErr)
			}
			// The old pack is only removed on success.
			if _, err := os.Stat(old); os.IsNotExist(err) == tc.wantErr {
				t.Fatalf("old pack: %v", err)
			}
			if got, _ := os.ReadFile(options); string(got) != tc.wantOptions {
				t.Fatalf("options.txt = %q, want %q", got, tc.wantOptions)
			}
		})
	}
}
