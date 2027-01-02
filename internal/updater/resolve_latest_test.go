package updater

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/caedis/gtnh-daily-updater/internal/assets"
	"github.com/caedis/gtnh-daily-updater/internal/diff"
	"github.com/caedis/gtnh-daily-updater/internal/downloader"
	"github.com/caedis/gtnh-daily-updater/internal/github"
	"github.com/caedis/gtnh-daily-updater/internal/maven"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestResolveLatestVersionsStaysOnPinnedSource(t *testing.T) {
	const fork, upstream = "github:gtnewhorizons/mod", "curseforge:1"
	tests := []struct {
		name, pin, want string
		versions        []assets.VersionAsset
		wantGitHub      bool
	}{
		{"fork pin ignores higher upstream", "1.1.74-GTNH", "1.1.74-GTNH", []assets.VersionAsset{
			{VersionTag: "2.10.0", Source: upstream}, {VersionTag: "1.1.74-GTNH", Source: fork}}, true},
		{"fork pin takes newer fork", "1.1.73-GTNH", "1.1.74-GTNH", []assets.VersionAsset{
			{VersionTag: "2.10.0", Source: upstream}, {VersionTag: "1.1.73-GTNH", Source: fork}, {VersionTag: "1.1.74-GTNH", Source: fork}}, true},
		{"upstream pin ignores higher fork", "1.0", "1.0", []assets.VersionAsset{
			{VersionTag: "1.0", Source: upstream}, {VersionTag: "3.0", Source: fork}}, false},
		{"pre-release pin is not lowered", "1.2-pre", "1.2-pre", []assets.VersionAsset{
			{VersionTag: "1.1", Source: fork}, {VersionTag: "1.2-pre", Source: fork}}, true},
		{"unknown source keeps pin", "1.0", "1.0", []assets.VersionAsset{
			{VersionTag: "1.0"}, {VersionTag: "1.1", Source: fork}}, false},
		{"pin missing from catalog", "1.0", "1.0", []assets.VersionAsset{
			{VersionTag: "1.1", Source: fork}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Offline client that records whether GitHub was asked.
			askedGitHub := false
			client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if strings.Contains(r.URL.Host, "github") {
					askedGitHub = true
				}
				return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
			})}
			defer github.SetHTTPClient(github.SetHTTPClient(client))
			oldMaven := maven.HTTPClient
			maven.HTTPClient = client
			defer func() { maven.HTTPClient = oldMaven }()

			db := &assets.AssetsDB{Mods: []assets.AssetEntry{{Name: "Mod", Versions: tt.versions}}}
			db.BuildIndex()
			changes := []diff.ModChange{{Name: "Mod", OldVersion: "0", NewVersion: tt.pin, Type: diff.Updated}}
			resolveLatestVersions(context.Background(), db, changes, nil, map[string]downloader.Download{}, Options{Concurrency: 1})

			if changes[0].NewVersion != tt.want {
				t.Errorf("version = %q, want %q", changes[0].NewVersion, tt.want)
			}
			if askedGitHub != tt.wantGitHub {
				t.Errorf("asked GitHub = %t, want %t", askedGitHub, tt.wantGitHub)
			}
		})
	}
}
