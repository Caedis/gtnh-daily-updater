package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/caedis/gtnh-daily-updater/internal/downloader"
	"github.com/caedis/gtnh-daily-updater/internal/semver"
)

// Release is the subset of GitHub's release API response we need.
type Release struct {
	TagName     string         `json:"tag_name"`
	Prerelease  bool           `json:"prerelease"`
	Draft       bool           `json:"draft"`
	PublishedAt time.Time      `json:"published_at"`
	Assets      []ReleaseAsset `json:"assets"`
}

// ReleaseAsset represents a downloadable file attached to a GitHub release.
type ReleaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	URL                string `json:"url"`    // API URL for authenticated downloads
	Digest             string `json:"digest"` // e.g. "sha256:abcdef..."
}

// Download returns how to download the asset. With a token the API URL comes
// first and the browser URL is tried without the token.
func (a ReleaseAsset) Download(token string) downloader.Download {
	dl := downloader.Download{URL: strings.TrimSpace(a.BrowserDownloadURL), Filename: strings.TrimSpace(a.Name)}
	if apiURL := strings.TrimSpace(a.URL); token != "" && apiURL != "" {
		dl.URL, dl.AnonURL, dl.IsGitHubAPI = apiURL, dl.URL, true
	}
	// Other digest algorithms are left unchecked.
	if sha, ok := strings.CutPrefix(a.Digest, "sha256:"); ok && sha != "" {
		dl.ExpectedHash, dl.HashAlgo = sha, "sha256"
	}
	return dl
}

// LatestResult holds the result of a GitHub latest-release lookup.
type LatestResult struct {
	Version  string
	Download downloader.Download
}

const releasesPerPage = 25

var githubHTTPClient = http.DefaultClient

// SetHTTPClient swaps the package-level HTTP client used for GitHub API calls
// and returns the previous client. Intended for tests.
func SetHTTPClient(c *http.Client) *http.Client {
	old := githubHTTPClient
	githubHTTPClient = c
	return old
}

// PickPrimaryJar selects the primary mod jar from a list of GitHub release assets.
// It looks for a .jar file whose name ends with "-{version}.jar", which excludes
// secondary artifacts like -dev, -api, -sources jars that append a classifier
// after the version (e.g. "ModName-1.4.7-dev.jar").
// Also handles tags with a "v" prefix (e.g. tag "v1.4.7" → filename uses "1.4.7").
// Falls back to the first .jar only when the release has a single jar asset.
func PickPrimaryJar(releaseAssets []ReleaseAsset, version string) *ReleaseAsset {
	version = strings.TrimSpace(version)
	// Try with the version as-is, and stripped of "v" prefix
	suffixes := []string{"-" + version + ".jar"}
	if stripped := strings.TrimPrefix(version, "v"); stripped != version {
		suffixes = append(suffixes, "-"+stripped+".jar")
	}
	for i, suffix := range suffixes {
		suffixes[i] = strings.ToLower(suffix)
	}

	var jars []*ReleaseAsset
	for i, asset := range releaseAssets {
		name := strings.TrimSpace(asset.Name)
		if !strings.EqualFold(filepath.Ext(name), ".jar") {
			continue
		}
		nameLower := strings.ToLower(name)
		for _, suffix := range suffixes {
			if strings.HasSuffix(nameLower, suffix) {
				return &releaseAssets[i]
			}
		}
		jars = append(jars, &releaseAssets[i])
	}

	// Only fall back if there's exactly one jar (no ambiguity)
	if len(jars) == 1 {
		return jars[0]
	}
	return nil
}

// PickJarMatching returns the single .jar asset whose name matches pattern.
// Returns nil on zero or multiple matches; callers should error with the
// candidate jar names so users can refine the pattern.
func PickJarMatching(releaseAssets []ReleaseAsset, pattern *regexp.Regexp) *ReleaseAsset {
	var matched *ReleaseAsset
	count := 0
	for i, asset := range releaseAssets {
		if !strings.EqualFold(filepath.Ext(asset.Name), ".jar") {
			continue
		}
		if pattern.MatchString(asset.Name) {
			matched = &releaseAssets[i]
			count++
		}
	}
	if count == 1 {
		return matched
	}
	return nil
}

// JarAssetNames returns the names of all .jar assets, for use in error
// messages when PickJarMatching fails.
func JarAssetNames(releaseAssets []ReleaseAsset) []string {
	var names []string
	for _, asset := range releaseAssets {
		if strings.EqualFold(filepath.Ext(asset.Name), ".jar") {
			names = append(names, asset.Name)
		}
	}
	return names
}

// FetchLatestRelease fetches recent releases from a GitHub repo and returns
// the highest semver release that has a .jar asset.
// When allowPre is false, pre-releases (Prerelease flag or "-pre" tag suffix) are skipped.
func FetchLatestRelease(ctx context.Context, repo, token string, allowPre bool) (*LatestResult, error) {
	apiURL := fmt.Sprintf("https://api.github.com/repos/%s/releases?per_page=%d", repo, releasesPerPage)
	releases, err := fetchReleases(ctx, apiURL, token)
	if err != nil {
		return nil, err
	}

	best, err := selectLatestResult(releases, token, allowPre)
	if err != nil {
		return nil, fmt.Errorf("repo %s: %w", repo, err)
	}
	return best, nil
}

func fetchReleases(ctx context.Context, apiURL, token string) ([]Release, error) {
	var releases []Release
	if err := FetchJSON(ctx, apiURL, token, &releases); err != nil {
		return nil, err
	}
	return releases, nil
}

// FetchJSONPreferToken is FetchJSON, retried without the token if that fails.
func FetchJSONPreferToken(ctx context.Context, url, token string, v any) error {
	err := FetchJSON(ctx, url, token, v)
	if err == nil || token == "" || ctx.Err() != nil {
		return err
	}
	if anonErr := FetchJSON(ctx, url, "", v); anonErr != nil {
		return fmt.Errorf("%w; without token: %w", err, anonErr)
	}
	return nil
}

// FetchJSON decodes the JSON served at url into v. An empty token sends no auth.
func FetchJSON(ctx context.Context, url, token string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("Authorization", "token "+token)
	}

	resp, err := githubHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(v)
}

func selectLatestResult(releases []Release, token string, allowPre bool) (*LatestResult, error) {
	var best *LatestResult
	for _, rel := range releases {
		tag := strings.TrimSpace(rel.TagName)
		if tag == "" {
			continue
		}
		if !allowPre && (rel.Prerelease || semver.IsPreRelease(tag)) {
			continue
		}
		// Compare against current best by semver before checking assets
		if best != nil && semver.Compare(tag, best.Version) <= 0 {
			continue
		}
		asset := PickPrimaryJar(rel.Assets, tag)
		if asset == nil {
			continue
		}

		dl := asset.Download(token)
		if dl.URL == "" {
			continue
		}
		best = &LatestResult{Version: tag, Download: dl}
	}

	if best == nil {
		return nil, fmt.Errorf("no non-prerelease with .jar asset found")
	}
	return best, nil
}

// FetchReleasesRaw fetches the recent releases for repo without filtering.
// Intended for callers that need full asset metadata (e.g. self-update).
func FetchReleasesRaw(ctx context.Context, repo, token string) ([]Release, error) {
	apiURL := fmt.Sprintf("https://api.github.com/repos/%s/releases?per_page=%d", repo, releasesPerPage)
	return fetchReleases(ctx, apiURL, token)
}

// FetchLatestReleaseTag returns the latest tag from a GitHub repo.
// Unlike FetchLatestRelease, it does not require a .jar asset.
// When allowPre is false, pre-releases (Prerelease flag or "-pre" tag suffix) are skipped.
func FetchLatestReleaseTag(ctx context.Context, repo, token string, allowPre bool) (string, error) {
	apiURL := fmt.Sprintf("https://api.github.com/repos/%s/releases?per_page=%d", repo, releasesPerPage)
	releases, err := fetchReleases(ctx, apiURL, token)
	if err != nil {
		return "", err
	}

	var best string
	for _, rel := range releases {
		tag := strings.TrimSpace(rel.TagName)
		if tag == "" {
			continue
		}
		if !allowPre && (rel.Prerelease || semver.IsPreRelease(tag)) {
			continue
		}
		if best == "" || semver.Compare(tag, best) > 0 {
			best = tag
		}
	}
	if best == "" {
		return "", fmt.Errorf("repo %s: no release found", repo)
	}
	return best, nil
}
