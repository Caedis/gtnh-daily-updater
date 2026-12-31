package updater

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/caedis/gtnh-daily-updater/internal/assets"
	"github.com/caedis/gtnh-daily-updater/internal/config"
)

func TestResolveModDownloadUsesCatalogHash(t *testing.T) {
	db := &assets.AssetsDB{Mods: []assets.AssetEntry{{
		Name:   "BiblioCraft",
		Source: "external",
		Versions: []assets.VersionAsset{
			{VersionTag: "1.0", Filename: "b.jar", DownloadURL: "https://cdn.test/b.jar", SHA256: "abc123"},
			{VersionTag: "0.9", Filename: "a.jar", DownloadURL: "https://cdn.test/a.jar"},
		},
	}}}
	db.BuildIndex()

	for _, token := range []string{"", "token"} {
		dl, ok := resolveModDownload(context.Background(), db, "BiblioCraft", "1.0", token, nil, nil)
		if !ok || dl.ExpectedHash != "abc123" || dl.HashAlgo != "sha256" || dl.IsGitHubAPI || dl.AnonURL != "" {
			t.Errorf("token=%q: ok=%t download=%+v", token, ok, dl)
		}
		dl, ok = resolveModDownload(context.Background(), db, "BiblioCraft", "0.9", token, nil, nil)
		if !ok || dl.ExpectedHash != "" || dl.HashAlgo != "" {
			t.Errorf("token=%q: unknown hash should disable the check, got %+v", token, dl)
		}
	}
}

func TestCatalogDownloadPrefersTokenThenAnonymous(t *testing.T) {
	db := &assets.AssetsDB{Mods: []assets.AssetEntry{{
		Name: "Angelica",
		Versions: []assets.VersionAsset{{
			VersionTag: "1.0", Filename: "a.jar",
			DownloadURL: "https://api.github.com/a", BrowserDownloadURL: "https://github.com/a",
		}},
	}}}
	db.BuildIndex()

	got, ok := catalogDownload(db, "Angelica", "1.0", "token")
	if want := (resolvedExtra{URL: "https://api.github.com/a", AnonURL: "https://github.com/a", Filename: "a.jar", IsGitHubAPI: true}); !ok || got != want {
		t.Errorf("with token: %+v", got)
	}
	got, ok = catalogDownload(db, "Angelica", "1.0", "")
	if want := (resolvedExtra{URL: "https://github.com/a", Filename: "a.jar"}); !ok || got != want {
		t.Errorf("without token: %+v", got)
	}
}

func TestGitHubExtraFallsBackToAnonymousAndSkipsMaven(t *testing.T) {
	var auths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auths = append(auths, r.Header.Get("Authorization"))
		if r.Header.Get("Authorization") != "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		writeJSON(t, w, map[string]any{"tag_name": "1.0", "assets": []any{map[string]any{
			"name": "Angelica-1.0.jar", "url": "https://api.github.com/a", "browser_download_url": "https://github.com/a",
		}}})
	}))
	defer server.Close()
	defer rewriteAllHTTPClients(t, server)()

	// Same name as a GTNH mod, which would otherwise get a Maven fallback.
	db := &assets.AssetsDB{Mods: []assets.AssetEntry{{Name: "Angelica"}}}
	db.BuildIndex()
	_, info, err := resolveExtraMod(t.Context(), "Angelica", config.ExtraModSpec{Source: "github:me/Angelica"}, db, "expired", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(auths) != 2 || auths[0] != "token expired" || auths[1] != "" {
		t.Errorf("lookup auth order = %q", auths)
	}
	dl, ok := resolveModDownload(t.Context(), db, "Angelica", "1.0", "expired", map[string]resolvedExtra{"Angelica": info}, nil)
	if !ok || dl.URL != "https://api.github.com/a" || !dl.IsGitHubAPI || dl.AnonURL != "https://github.com/a" {
		t.Errorf("download = %+v", dl)
	}
	if dl.MavenFallback != nil {
		t.Error("github: extra must not fall back to Maven")
	}
}
