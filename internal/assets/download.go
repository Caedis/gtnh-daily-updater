package assets

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/caedis/gtnh-daily-updater/internal/downloader"
	"github.com/caedis/gtnh-daily-updater/internal/maven"
)

// Download returns how to download a mod version: from the catalog, or from
// Maven when the catalog lacks it. GitHub downloads try the token first, then
// anonymously, then Maven.
func (db *AssetsDB) Download(ctx context.Context, modName, version, githubToken string) (downloader.Download, error) {
	dl, ok := db.catalogDownload(modName, version, githubToken)
	if ok {
		if db.IsGTNH(modName) {
			maven.AddFallback(&dl, modName, version)
		}
		return dl, nil
	}
	if !db.IsGTNH(modName) {
		return downloader.Download{}, fmt.Errorf("no download found for mod %q version %q", modName, version)
	}
	return maven.Download(ctx, modName, version)
}

func (db *AssetsDB) catalogDownload(modName, version, githubToken string) (downloader.Download, bool) {
	entry := db.LookupMod(modName)
	if entry == nil {
		return downloader.Download{}, false
	}
	i := slices.IndexFunc(entry.Versions, func(v VersionAsset) bool { return v.VersionTag == version })
	if i < 0 {
		return downloader.Download{}, false
	}
	dl := entry.Versions[i].Download(githubToken)
	dl.ModName = modName
	return dl, dl.URL != ""
}

// Download returns how to download the asset. The token is only used for GitHub
// API URLs, so it is never sent to other hosts.
func (v VersionAsset) Download(githubToken string) downloader.Download {
	dl := downloader.Download{URL: v.DownloadURL, Filename: v.Filename}
	if strings.HasPrefix(v.DownloadURL, "https://api.github.com/") {
		if githubToken != "" {
			dl.AnonURL, dl.IsGitHubAPI = v.BrowserDownloadURL, true
		} else {
			dl.URL = v.BrowserDownloadURL
		}
	}
	if v.SHA256 != "" {
		dl.ExpectedHash, dl.HashAlgo = v.SHA256, "sha256"
	}
	return dl
}
