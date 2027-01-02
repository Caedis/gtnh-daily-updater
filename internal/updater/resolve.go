package updater

import (
	"context"
	"strings"
	"sync"

	"github.com/caedis/gtnh-daily-updater/internal/assets"
	"github.com/caedis/gtnh-daily-updater/internal/diff"
	"github.com/caedis/gtnh-daily-updater/internal/downloader"
	"github.com/caedis/gtnh-daily-updater/internal/github"
	"github.com/caedis/gtnh-daily-updater/internal/logging"
	"github.com/caedis/gtnh-daily-updater/internal/maven"
	"github.com/caedis/gtnh-daily-updater/internal/semver"
)

// resolveModDownload resolves how to download a mod: from extras, --latest
// results, or the assets DB.
func resolveModDownload(ctx context.Context, db *assets.AssetsDB, modName, version, githubToken string, extraDownloads, latestDownloads map[string]downloader.Download) (downloader.Download, error) {
	if dl, ok := extraDownloads[modName]; ok {
		return dl, nil
	}
	if dl, ok := latestDownloads[modName]; ok {
		return dl, nil
	}
	return db.Download(ctx, modName, version, githubToken)
}

// resolveLatestVersions overrides manifest-pinned versions with the latest available.
// Mods stay on the source (repo or CurseForge project) their pin comes from.
// Pass 1 checks the assets DB; Pass 2 checks Maven metadata for GTNH mods to
// catch versions not yet in the DB; Pass 3 checks GitHub releases when a token
// is available.
func resolveLatestVersions(ctx context.Context, db *assets.AssetsDB, changes []diff.ModChange, extraDownloads map[string]downloader.Download, latestDownloads map[string]downloader.Download, opts Options) {
	// Pass 1: use assets DB to find latest versions
	for i, c := range changes {
		if c.Type == diff.Removed {
			continue
		}
		if _, isExtra := extraDownloads[c.Name]; isExtra {
			continue
		}
		latestVer := db.LatestFromPinnedSource(c.Name, c.NewVersion, opts.AllowPreRelease)
		if latestVer != c.NewVersion {
			logging.Debugf("Verbose: assets latest override %s %s -> %s\n", c.Name, c.NewVersion, latestVer)
			changes[i].NewVersion = latestVer
			if c.Type == diff.Unchanged {
				changes[i].Type = diff.Updated
			}
		}
	}

	// Pass 2: for each GTNH-hosted mod resolve the latest release preferring
	// GitHub (token if available, anonymous fallback) and dropping to Nexus/Maven
	// only when GitHub is unreachable. A reachable GitHub response is authoritative.
	logging.Infoln("Checking GitHub and Maven for latest versions...")

	type latestResult struct {
		idx     int
		version string
		extra   *downloader.Download // non-nil when resolved from GitHub
	}

	var (
		mu      sync.Mutex
		results []latestResult
		wg      sync.WaitGroup
		sem     = make(chan struct{}, opts.Concurrency)
	)

	for i, c := range changes {
		if c.Type == diff.Removed {
			continue
		}
		if _, isExtra := extraDownloads[c.Name]; isExtra {
			continue
		}
		// Mods pinned to another source must not jump to the GTNH build.
		if !db.IsGTNH(c.Name) || !db.IsGTNHRelease(c.Name, c.NewVersion) {
			continue
		}

		wg.Add(1)
		go func(idx int, name, currentVer string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			if repo := db.GitHubRepo(name); repo != "" {
				if gh := fetchLatestReleasePreferToken(ctx, repo, opts.GithubToken, opts.AllowPreRelease); gh != nil {
					// GitHub reachable: authoritative. Override only when newer.
					if semver.Compare(gh.Version, currentVer) > 0 {
						extra := downloader.Download{
							ModName:     name,
							URL:         gh.URL,
							AnonURL:     gh.AnonURL,
							Filename:    gh.Filename,
							IsGitHubAPI: gh.IsAPI,
						}
						if d := strings.TrimPrefix(gh.Digest, "sha256:"); d != "" && d != gh.Digest {
							extra.ExpectedHash = d
							extra.HashAlgo = "sha256"
						}
						maven.AddFallback(&extra, name, gh.Version)
						mu.Lock()
						results = append(results, latestResult{idx: idx, version: gh.Version, extra: &extra})
						mu.Unlock()
					}
					return // do not consult Maven
				}
			}

			// GitHub unreachable (or no known repo): fall back to Nexus/Maven.
			var mavenVer string
			var err error
			if opts.AllowPreRelease {
				mavenVer, err = maven.LatestAnyVersion(ctx, name)
			} else {
				mavenVer, err = maven.LatestNonPreVersion(ctx, name)
			}
			if err != nil {
				return
			}
			if semver.Compare(mavenVer, currentVer) > 0 {
				mu.Lock()
				results = append(results, latestResult{idx: idx, version: mavenVer})
				mu.Unlock()
			}
		}(i, c.Name, c.NewVersion)
	}
	wg.Wait()

	for _, r := range results {
		logging.Debugf("Verbose: latest override %s %s -> %s (github=%t)\n", changes[r.idx].Name, changes[r.idx].NewVersion, r.version, r.extra != nil)
		changes[r.idx].NewVersion = r.version
		if changes[r.idx].Type == diff.Unchanged {
			changes[r.idx].Type = diff.Updated
		}
		if r.extra != nil {
			latestDownloads[changes[r.idx].Name] = *r.extra
		}
	}

	// After all overrides, a downgrade/update can collapse back to the currently
	// installed version. Normalize these to unchanged so we don't print or apply
	// no-op updates like "x -> x".
	for i := range changes {
		if changes[i].Type == diff.Updated && changes[i].OldVersion == changes[i].NewVersion {
			changes[i].Type = diff.Unchanged
		}
	}
}

// fetchLatestReleasePreferToken resolves a repo's latest GitHub release,
// preferring an authenticated request when a token is set and retrying once
// anonymously if the authenticated attempt errors. Returns nil only when GitHub
// is unreachable after both attempts.
func fetchLatestReleasePreferToken(ctx context.Context, repo, token string, allowPre bool) *github.LatestResult {
	gh, err := github.FetchLatestRelease(ctx, repo, token, allowPre)
	if err != nil && token != "" {
		gh, err = github.FetchLatestRelease(ctx, repo, "", allowPre)
	}
	if err != nil {
		return nil
	}
	return gh
}
