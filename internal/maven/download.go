package maven

import (
	"context"
	"strings"

	"github.com/caedis/gtnh-daily-updater/internal/downloader"
)

// Download returns the download of a mod's Maven jar. Its bytes can differ from
// the cataloged jar, so it is checked against Maven's own hash.
func Download(ctx context.Context, modName, version string) (downloader.Download, error) {
	url, filename, err := DownloadURL(ctx, modName, version)
	if err != nil {
		return downloader.Download{}, err
	}
	dl := downloader.Download{URL: url, Filename: filename, ModName: modName}
	if sha, _ := FetchSHA256(ctx, url); sha != "" {
		dl.ExpectedHash, dl.HashAlgo = sha, "sha256"
	}
	return dl, nil
}

// AddFallback makes a GitHub download of a GTNH mod fall back to Maven.
func AddFallback(dl *downloader.Download, modName, version string) {
	url := strings.ToLower(dl.URL)
	if !dl.IsGitHubAPI && !strings.HasPrefix(url, "https://api.github.com/") && !strings.HasPrefix(url, "https://github.com/") {
		return
	}
	dl.MavenFallback = func(ctx context.Context) (string, string, error) {
		fallback, err := Download(ctx, modName, version)
		return fallback.URL, fallback.ExpectedHash, err
	}
}
