package assets

import "testing"

func TestDownload(t *testing.T) {
	db := &AssetsDB{Mods: []AssetEntry{
		{Name: "BiblioCraft", Source: "external", Versions: []VersionAsset{
			{VersionTag: "1.0", Filename: "b.jar", DownloadURL: "https://cdn.test/b.jar", SHA256: "abc123"},
			{VersionTag: "0.9", Filename: "a.jar", DownloadURL: "https://cdn.test/a.jar"},
		}},
		{Name: "Angelica", Versions: []VersionAsset{
			{VersionTag: "1.0", Filename: "a.jar", DownloadURL: "https://api.github.com/a", BrowserDownloadURL: "https://github.com/a"},
		}},
	}}
	db.BuildIndex()

	for _, tt := range []struct {
		mod, version, token string
		url, anonURL, hash  string
		maven               bool
	}{
		{"BiblioCraft", "1.0", "", "https://cdn.test/b.jar", "", "abc123", false},
		// The token is only for the GitHub API.
		{"BiblioCraft", "0.9", "token", "https://cdn.test/a.jar", "", "", false},
		{"Angelica", "1.0", "token", "https://api.github.com/a", "https://github.com/a", "", true},
		{"Angelica", "1.0", "", "https://github.com/a", "", "", true},
	} {
		dl, err := db.Download(t.Context(), tt.mod, tt.version, tt.token)
		if err != nil {
			t.Errorf("%s %s: %v", tt.mod, tt.version, err)
			continue
		}
		if dl.URL != tt.url || dl.AnonURL != tt.anonURL || dl.IsGitHubAPI != (tt.anonURL != "") || dl.ExpectedHash != tt.hash || (dl.HashAlgo == "sha256") != (tt.hash != "") {
			t.Errorf("%s %s token=%q: %+v", tt.mod, tt.version, tt.token, dl)
		}
		if (dl.MavenFallback != nil) != tt.maven || dl.ModName != tt.mod {
			t.Errorf("%s %s: Maven fallback = %v, mod name = %q", tt.mod, tt.version, dl.MavenFallback != nil, dl.ModName)
		}
	}
	if dl, err := db.Download(t.Context(), "BiblioCraft", "2.0", ""); err == nil {
		t.Errorf("unknown version of an external mod: %+v, want an error", dl)
	}
}
