package updater

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/caedis/gtnh-daily-updater/internal/assets"
	"github.com/caedis/gtnh-daily-updater/internal/config"
	"github.com/caedis/gtnh-daily-updater/internal/curseforge"
	"github.com/caedis/gtnh-daily-updater/internal/diff"
	"github.com/caedis/gtnh-daily-updater/internal/downloader"
	"github.com/caedis/gtnh-daily-updater/internal/github"
	"github.com/caedis/gtnh-daily-updater/internal/logging"
	"github.com/caedis/gtnh-daily-updater/internal/maven"
	"github.com/caedis/gtnh-daily-updater/internal/modrinth"
	"github.com/caedis/gtnh-daily-updater/internal/semver"
)

// resolveModDownload resolves how to download a mod: from extras, --latest
// results, the catalog, or Maven when the catalog lacks the version. GitHub
// downloads try the token first, then anonymously, then Maven.
func resolveModDownload(ctx context.Context, db *assets.AssetsDB, modName, version, githubToken string, extraDownloads, latestDownloads map[string]resolvedExtra) (dl downloader.Download, ok bool) {
	info, ok := extraDownloads[modName]
	if !ok {
		info, ok = latestDownloads[modName]
	}
	if !ok {
		info, ok = catalogDownload(db, modName, version, githubToken)
	}
	if !ok && db.IsGTNH(modName) {
		var err error
		info, err = mavenDownload(ctx, modName, version)
		ok = err == nil
	}
	if !ok {
		return downloader.Download{}, false
	}

	dl = downloader.Download{
		URL:          info.URL,
		AnonURL:      info.AnonURL,
		Filename:     info.Filename,
		ModName:      modName,
		IsGitHubAPI:  info.IsGitHubAPI,
		ExpectedHash: info.ExpectedHash,
		HashAlgo:     info.HashAlgo,
	}
	if !info.NoMaven && db.IsGTNH(modName) && isGitHubDownload(dl.URL, dl.IsGitHubAPI) {
		dl.MavenFallback = func(ctx context.Context) (string, string, error) {
			info, err := mavenDownload(ctx, modName, version)
			return info.URL, info.ExpectedHash, err
		}
	}
	return dl, true
}

// catalogDownload builds a mod's download from its catalog entry. Only GitHub
// API URLs use the token, so it is never sent to other hosts.
func catalogDownload(db *assets.AssetsDB, modName, version, githubToken string) (resolvedExtra, bool) {
	url, filename, isAPI, err := db.ResolveDownload(modName, version)
	if err != nil {
		return resolvedExtra{}, false
	}
	info := resolvedExtra{URL: url, Filename: filename}
	if isAPI && githubToken != "" {
		if apiURL, _, err := db.ResolveDownloadWithAuth(modName, version); err == nil {
			info.URL, info.AnonURL, info.IsGitHubAPI = apiURL, url, true
		}
	}
	if sha := db.SHA256(modName, version); sha != "" {
		info.ExpectedHash = sha
		info.HashAlgo = "sha256"
	}
	return info, info.URL != ""
}

// mavenDownload looks up a mod's Maven jar. Its bytes can differ from the
// cataloged jar, so it is checked against Maven's own hash.
func mavenDownload(ctx context.Context, modName, version string) (resolvedExtra, error) {
	url, filename, err := maven.DownloadURL(ctx, modName, version)
	if err != nil {
		return resolvedExtra{}, err
	}
	info := resolvedExtra{URL: url, Filename: filename}
	if sha, _ := maven.FetchSHA256(ctx, url); sha != "" {
		info.ExpectedHash = sha
		info.HashAlgo = "sha256"
	}
	return info, nil
}

func isGitHubDownload(rawURL string, isGitHubAPI bool) bool {
	if isGitHubAPI {
		return true
	}
	url := strings.ToLower(strings.TrimSpace(rawURL))
	return strings.HasPrefix(url, "https://api.github.com/") || strings.HasPrefix(url, "https://github.com/")
}

// resolveLatestVersions overrides manifest-pinned versions with the latest available.
// Mods stay on the source (repo or CurseForge project) their pin comes from.
// Pass 1 checks the assets DB; Pass 2 checks Maven metadata for GTNH mods to
// catch versions not yet in the DB; Pass 3 checks GitHub releases when a token
// is available.
func resolveLatestVersions(ctx context.Context, db *assets.AssetsDB, changes []diff.ModChange, extraDownloads map[string]resolvedExtra, latestDownloads map[string]resolvedExtra, opts Options) {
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
		extra   *resolvedExtra // non-nil when resolved from GitHub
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
						extra := resolvedExtra{
							URL:         gh.URL,
							AnonURL:     gh.AnonURL,
							Filename:    gh.Filename,
							IsGitHubAPI: gh.IsAPI,
						}
						if d := strings.TrimPrefix(gh.Digest, "sha256:"); d != "" && d != gh.Digest {
							extra.ExpectedHash = d
							extra.HashAlgo = "sha256"
						}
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

// resolveExtraMod resolves an extra mod spec into version/side info and download details.
func resolveExtraMod(ctx context.Context, name string, spec config.ExtraModSpec, db *assets.AssetsDB, githubToken, curseforgeKey string, latest bool) (diff.ResolvedExtraMod, resolvedExtra, error) {
	modSide := spec.Side
	if modSide == "" {
		modSide = "BOTH"
	}
	logging.Debugf("Verbose: resolveExtraMod name=%s source=%q requested-version=%q side=%s latest=%t\n", name, spec.Source, spec.Version, modSide, latest)

	switch {
	case spec.Source == "":
		// Assets DB source
		version := spec.Version
		if version == "" || latest {
			var v string
			var err error
			if latest {
				v, err = db.LatestNonPreVersion(name)
			} else {
				v, err = db.LatestVersion(name)
			}
			if err != nil {
				return diff.ResolvedExtraMod{}, resolvedExtra{}, err
			}
			version = v
		}

		dlInfo, ok := catalogDownload(db, name, version, githubToken)
		if !ok {
			if !db.IsGTNH(name) {
				return diff.ResolvedExtraMod{}, resolvedExtra{}, fmt.Errorf("no download found for mod %q version %q", name, version)
			}
			// Pinned versions missing from the catalog may still be on Maven.
			var err error
			if dlInfo, err = mavenDownload(ctx, name, version); err != nil {
				return diff.ResolvedExtraMod{}, resolvedExtra{}, err
			}
		}
		return diff.ResolvedExtraMod{Version: version, Side: modSide}, dlInfo, nil

	case strings.HasPrefix(spec.Source, "curseforge:"):
		if curseforgeKey == "" {
			return diff.ResolvedExtraMod{}, resolvedExtra{}, fmt.Errorf("CURSEFORGE_API_KEY is required for CurseForge mods (set via env or --curseforge-key)")
		}
		rest := strings.TrimPrefix(spec.Source, "curseforge:")
		projectID, fileID, channel, err := curseforge.ParseSource(rest)
		if err != nil {
			return diff.ResolvedExtraMod{}, resolvedExtra{}, err
		}

		var file curseforge.File
		if fileID != 0 {
			file, err = curseforge.FetchFile(ctx, projectID, fileID, curseforgeKey)
		} else {
			maxType, _ := curseforge.ParseChannel(channel) // already validated by ParseSource
			file, err = curseforge.FetchLatestFile(ctx, projectID, curseforge.GTNHGameVersion, curseforgeKey, maxType)
		}
		if err != nil {
			return diff.ResolvedExtraMod{}, resolvedExtra{}, err
		}

		downloadURL, err := curseforge.ResolveDownloadURL(ctx, projectID, file, curseforgeKey)
		if err != nil {
			return diff.ResolvedExtraMod{}, resolvedExtra{}, err
		}

		version := strconv.Itoa(file.ID)
		logging.Debugf("Verbose: extra mod %s CurseForge project=%d file=%d filename=%s\n", name, projectID, file.ID, file.FileName)
		extra := resolvedExtra{URL: downloadURL, Filename: file.FileName}
		if sha := file.SHA1(); sha != "" {
			extra.ExpectedHash = sha
			extra.HashAlgo = "sha1"
		}
		return diff.ResolvedExtraMod{Version: version, Side: modSide}, extra, nil

	case strings.HasPrefix(spec.Source, "modrinth:"):
		rest := strings.TrimPrefix(spec.Source, "modrinth:")
		project, versionID, channel, err := modrinth.ParseSource(rest)
		if err != nil {
			return diff.ResolvedExtraMod{}, resolvedExtra{}, err
		}

		var ver modrinth.Version
		if versionID != "" {
			ver, err = modrinth.FetchVersion(ctx, versionID)
		} else {
			maxRank, _ := modrinth.ParseChannel(channel) // already validated by ParseSource
			ver, err = modrinth.FetchLatestVersion(ctx, project, modrinth.GTNHGameVersion, modrinth.GTNHLoader, maxRank)
		}
		if err != nil {
			return diff.ResolvedExtraMod{}, resolvedExtra{}, err
		}

		file, err := modrinth.PrimaryFile(ver)
		if err != nil {
			return diff.ResolvedExtraMod{}, resolvedExtra{}, err
		}

		logging.Debugf("Verbose: extra mod %s Modrinth project=%s version=%s filename=%s\n", name, project, ver.ID, file.Filename)
		extra := resolvedExtra{URL: file.URL, Filename: file.Filename}
		if file.Hashes.SHA512 != "" {
			extra.ExpectedHash = file.Hashes.SHA512
			extra.HashAlgo = "sha512"
		}
		return diff.ResolvedExtraMod{Version: ver.ID, Side: modSide}, extra, nil

	case strings.HasPrefix(spec.Source, "github:"):
		repo := strings.TrimPrefix(spec.Source, "github:")
		version := spec.Version
		logging.Debugf("Verbose: extra mod %s using GitHub source repo=%s requested-version=%q\n", name, repo, version)

		// Fetch releases
		var apiURL string
		if version == "" {
			apiURL = fmt.Sprintf("https://api.github.com/repos/%s/releases/latest", repo)
		} else {
			apiURL = fmt.Sprintf("https://api.github.com/repos/%s/releases/tags/%s", repo, version)
		}

		var release github.Release
		if err := github.FetchJSONPreferToken(ctx, apiURL, githubToken, &release); err != nil {
			return diff.ResolvedExtraMod{}, resolvedExtra{}, fmt.Errorf("fetching GitHub release %s: %w", apiURL, err)
		}

		version = release.TagName

		var asset *github.ReleaseAsset
		if strings.TrimSpace(spec.Match) != "" {
			re, err := regexp.Compile(spec.Match)
			if err != nil {
				return diff.ResolvedExtraMod{}, resolvedExtra{}, fmt.Errorf("invalid match pattern %q for extra %s: %w", spec.Match, name, err)
			}
			asset = github.PickJarMatching(release.Assets, re)
			if asset == nil {
				candidates := github.JarAssetNames(release.Assets)
				return diff.ResolvedExtraMod{}, resolvedExtra{}, fmt.Errorf("match pattern %q for extra %s did not uniquely identify a jar in release %s of %s; candidates: %s", spec.Match, name, version, repo, strings.Join(candidates, ", "))
			}
		} else {
			asset = github.PickPrimaryJar(release.Assets, version)
			if asset == nil {
				return diff.ResolvedExtraMod{}, resolvedExtra{}, fmt.Errorf("no primary .jar asset found in release %s of %s", version, repo)
			}
		}
		downloadURL := asset.BrowserDownloadURL
		anonURL := ""
		isGitHubAPI := false
		if githubToken != "" && strings.TrimSpace(asset.URL) != "" {
			anonURL = strings.TrimSpace(downloadURL)
			downloadURL = strings.TrimSpace(asset.URL)
			isGitHubAPI = true
		}
		if strings.TrimSpace(downloadURL) == "" {
			return diff.ResolvedExtraMod{}, resolvedExtra{}, fmt.Errorf("release asset %s has no download URL", asset.Name)
		}
		logging.Debugf("Verbose: extra mod %s GitHub release=%s asset=%s\n", name, version, asset.Name)
		extra := resolvedExtra{URL: downloadURL, AnonURL: anonURL, Filename: asset.Name, IsGitHubAPI: isGitHubAPI, NoMaven: true}
		if d := strings.TrimPrefix(asset.Digest, "sha256:"); d != "" && d != asset.Digest {
			extra.ExpectedHash = d
			extra.HashAlgo = "sha256"
		}
		return diff.ResolvedExtraMod{Version: version, Side: modSide}, extra, nil

	default:
		// Direct URL source
		url := spec.Source
		filename := path.Base(url)
		if filename == "" || filename == "." || filename == "/" {
			filename = name + ".jar"
		}
		version := spec.Version
		if version == "" {
			version = url // use URL as version identifier
		}
		logging.Debugf("Verbose: extra mod %s using direct URL filename=%s\n", name, filename)

		return diff.ResolvedExtraMod{Version: version, Side: modSide}, resolvedExtra{
			URL:      url,
			Filename: filename,
		}, nil
	}
}
