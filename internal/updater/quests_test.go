package updater

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/caedis/gtnh-daily-updater/internal/assets"
	"github.com/caedis/gtnh-daily-updater/internal/config"
	"github.com/caedis/gtnh-daily-updater/internal/gitconfigs"
	"github.com/caedis/gtnh-daily-updater/internal/manifest"
)

func TestRunRefreshesDefaultQuests(t *testing.T) {
	const tag = "2.10.0-nightly-2026-12-31"
	var packed bytes.Buffer
	gz := gzip.NewWriter(&packed)
	_, _ = gz.Write([]byte(`{"format:8":"3.0.0"}`))
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name      string
		entry     []byte // nil omits the archive from the release
		recorded  string
		status    int
		want      string
		wantErr   bool
		wantState string
		missing   bool
	}{
		{name: "replace stale", entry: packed.Bytes(), want: packed.String(), wantState: tag},
		{name: "already current", entry: packed.Bytes(), recorded: tag, want: "old", wantState: tag},
		{name: "restore deleted", entry: packed.Bytes(), recorded: tag, missing: true, want: packed.String(), wantState: tag},
		{name: "release predates archive", want: "old", wantState: tag},
		{name: "corrupt archive", entry: []byte("broken"), want: "old", wantErr: true},
		{name: "missing release", status: http.StatusNotFound, want: "old", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Padding puts the archive past the first block.
			padding := make([]byte, rangeBlockSize*5/2)
			rand.New(rand.NewSource(1)).Read(padding)
			files := map[string][]byte{"padding": padding}
			if tc.entry != nil {
				files[gitconfigs.DefaultQuestsArchivePath] = tc.entry
			}
			var release bytes.Buffer
			writer := zip.NewWriter(&release)
			for _, name := range []string{"padding", gitconfigs.DefaultQuestsArchivePath} {
				body, ok := files[name]
				if !ok {
					continue
				}
				entry, err := writer.Create(name)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := entry.Write(body); err != nil {
					t.Fatal(err)
				}
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/"+tag+"/"+tag+".zip" {
					t.Errorf("unexpected request: %s", r.URL.Path)
				}
				if tc.status != 0 {
					w.WriteHeader(tc.status)
					return
				}
				http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(release.Bytes()))
			}))
			defer server.Close()
			old := packReleaseURL
			packReleaseURL = server.URL
			defer func() { packReleaseURL = old }()

			// Servers load the default quests too.
			instance := t.TempDir()
			dest := filepath.Join(instance, filepath.FromSlash(gitconfigs.DefaultQuestsArchivePath))
			if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(dest, []byte("old"), 0644); err != nil {
				t.Fatal(err)
			}
			if tc.missing {
				if err := os.Remove(dest); err != nil {
					t.Fatal(err)
				}
			}
			state := config.LocalState{Side: "server", Mode: manifest.ModeDaily, ConfigVersion: tag, DefaultQuestsVersion: tc.recorded}
			if err := state.Save(instance); err != nil {
				t.Fatal(err)
			}

			result, err := Run(context.Background(), Options{
				InstanceDir: instance, NoVersionStamp: true,
				Shared: &SharedData{Mode: manifest.ModeDaily, Manifest: &manifest.DailyManifest{Config: tag}, AssetsDB: &assets.AssetsDB{}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if (len(result.Warnings) > 0) != tc.wantErr {
				t.Fatalf("Warnings = %v, want error %v", result.Warnings, tc.wantErr)
			}
			if got, err := os.ReadFile(dest); err != nil || string(got) != tc.want {
				t.Fatalf("archive = %q, %v; want %q", got, err, tc.want)
			}
			saved, err := config.Load(instance)
			if err != nil {
				t.Fatal(err)
			}
			if saved.DefaultQuestsVersion != tc.wantState {
				t.Errorf("DefaultQuestsVersion = %q, want %q", saved.DefaultQuestsVersion, tc.wantState)
			}
		})
	}
}
