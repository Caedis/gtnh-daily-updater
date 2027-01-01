package assets

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/caedis/gtnh-daily-updater/internal/fileutil"
	"github.com/caedis/gtnh-daily-updater/internal/maven"
	"github.com/caedis/gtnh-daily-updater/internal/semver"
)

// AssetsURL is the DreamAssemblerXXL source archive holding the split catalog.
const AssetsURL = "https://codeload.github.com/GTNewHorizons/DreamAssemblerXXL/tar.gz/refs/heads/master"

type AssetsDB struct {
	Config       AssetEntry
	Mods         []AssetEntry
	Translations AssetEntry

	// Dev build counters, used for the displayed pack version.
	LatestDaily        int
	LatestExperimental int

	// Index built after parsing
	modIndex           map[string]*AssetEntry
	idNames            map[string]string // catalog ID → mod name
	versionFilenameIdx map[string]string // "ModName/version" → filename
}

const githubSourcePrefix = "github:"

type AssetEntry struct {
	ID            string         `json:"-"`
	Name          string         `json:"name"`
	LatestVersion string         `json:"latest_version"`
	Versions      []VersionAsset `json:"versions"`
	License       string         `json:"license"`
	Side          string         `json:"side"`
	Source        string         `json:"-"` // empty for GTNH-hosted mods
}

type VersionAsset struct {
	VersionTag         string `json:"version_tag"`
	Filename           string `json:"filename"`
	DownloadURL        string `json:"download_url"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Prerelease         bool   `json:"prerelease"`
	SHA256             string `json:"sha256"` // empty when the catalog has none
	Source             string `json:"-"`      // "github:owner/repo" (lowercase), "curseforge:id", or empty when unknown
}

// Fetch downloads and parses the assets DB from GitHub.
func Fetch(ctx context.Context) (*AssetsDB, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, AssetsURL, nil)
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching assets: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetching assets: HTTP %d", resp.StatusCode)
	}

	db, err := parseCatalog(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("parsing assets: %w", err)
	}
	return db, nil
}

func (db *AssetsDB) BuildIndex() {
	db.modIndex = make(map[string]*AssetEntry, len(db.Mods))
	db.idNames = make(map[string]string, len(db.Mods))
	db.versionFilenameIdx = make(map[string]string)
	for i := range db.Mods {
		// Sort versions by semver descending so newest is first
		slices.SortFunc(db.Mods[i].Versions, func(a, b VersionAsset) int {
			return semver.Compare(b.VersionTag, a.VersionTag) // reversed for descending
		})
		db.modIndex[db.Mods[i].Name] = &db.Mods[i]
		db.idNames[db.Mods[i].ID] = db.Mods[i].Name
		for _, v := range db.Mods[i].Versions {
			key := db.Mods[i].Name + "/" + v.VersionTag
			if v.Filename != "" {
				db.versionFilenameIdx[key] = v.Filename
			} else {
				db.versionFilenameIdx[key] = maven.MavenFilename(db.Mods[i].Name, v.VersionTag)
			}
		}
	}
	// Sort config versions by semver descending so newest is first
	slices.SortFunc(db.Config.Versions, func(a, b VersionAsset) int {
		return semver.Compare(b.VersionTag, a.VersionTag)
	})
}

// NameForID returns the mod name for a catalog ID.
func (db *AssetsDB) NameForID(id string) (string, bool) {
	name, ok := db.idNames[id]
	return name, ok
}

// LookupMod finds a mod by name in the index.
func (db *AssetsDB) LookupMod(name string) *AssetEntry {
	return db.modIndex[name]
}

// FilenameForVersion returns the expected jar filename for a mod at a given version.
// Falls back to the Maven-style filename when no explicit filename is recorded.
func (db *AssetsDB) FilenameForVersion(modName, version string) (string, bool) {
	fn, ok := db.versionFilenameIdx[modName+"/"+version]
	return fn, ok
}

// IsGTNH returns true if the mod is hosted by GTNewHorizons (Source == "").
func (db *AssetsDB) IsGTNH(modName string) bool {
	entry := db.LookupMod(modName)
	return entry != nil && entry.Source == ""
}

// GitHubRepo returns the "owner/repo" string for a mod's GitHub repository.
// For GTNH-hosted mods (Source == ""), the repo is GTNewHorizons/<modName>.
// For external mods, it attempts to parse the repo from the download URLs.
// Returns empty string if the repo cannot be determined.
func (db *AssetsDB) GitHubRepo(modName string) string {
	entry := db.LookupMod(modName)
	if entry == nil {
		return ""
	}
	if entry.Source == "" {
		return "GTNewHorizons/" + modName
	}
	// Try to extract owner/repo from a GitHub download URL
	for _, v := range entry.Versions {
		for _, u := range []string{v.DownloadURL, v.BrowserDownloadURL} {
			if repo := parseGitHubRepo(u); repo != "" {
				return repo
			}
		}
	}
	return ""
}

// parseGitHubRepo extracts "owner/repo" from a GitHub URL.
// Handles api.github.com/repos/owner/repo/... and github.com/owner/repo/...
func parseGitHubRepo(rawURL string) string {
	if rawURL == "" {
		return ""
	}
	// https://api.github.com/repos/owner/repo/...
	if after, ok := strings.CutPrefix(rawURL, "https://api.github.com/repos/"); ok {
		parts := strings.SplitN(after, "/", 3)
		if len(parts) >= 2 {
			return parts[0] + "/" + parts[1]
		}
	}
	// https://github.com/owner/repo/...
	if after, ok := strings.CutPrefix(rawURL, "https://github.com/"); ok {
		parts := strings.SplitN(after, "/", 3)
		if len(parts) >= 2 {
			return parts[0] + "/" + parts[1]
		}
	}
	return ""
}

// FilenameMatch represents a mod identified by its jar filename.
type FilenameMatch struct {
	ModName string
	Version string
	Side    string
	// RawFilename is the canonical assets-DB filename this match was indexed
	// under, before any cross-OS sanitization. Recording it lets the updater
	// recompute the expected on-disk name if the sanitization rules change,
	// renaming an existing jar instead of re-downloading a duplicate.
	RawFilename string
}

// BuildFilenameIndex creates a reverse index from jar filename to mod name + version.
// For duplicate filenames, all matches are returned. For GTNH-hosted mods (Source == ""),
// Maven-style filenames (ModName-Version.jar) are also indexed.
//
// Each raw filename is additionally indexed under its sanitized form (see
// fileutil.SanitizeFilename) so that a jar written to disk with a cross-OS-safe
// name still resolves back to its mod on the next scan. The match's RawFilename
// always carries the canonical (pre-sanitization) name.
func (db *AssetsDB) BuildFilenameIndex() map[string][]FilenameMatch {
	idx := make(map[string][]FilenameMatch)
	add := func(rawName string, mod AssetEntry, v VersionAsset) {
		if rawName == "" {
			return
		}
		match := FilenameMatch{
			ModName:     mod.Name,
			Version:     v.VersionTag,
			Side:        mod.Side,
			RawFilename: rawName,
		}
		// Index under every name this jar may carry on disk (raw, current
		// sanitized form, and legacy sanitized forms) so a file written by any
		// past sanitization rule still resolves back to its mod.
		for _, key := range fileutil.FilenameVariants(rawName) {
			idx[key] = append(idx[key], match)
		}
	}
	for _, mod := range db.Mods {
		isGTNH := mod.Source == ""
		for _, v := range mod.Versions {
			add(v.Filename, mod, v)
			// Also index the Maven-style filename for GTNH-hosted mods
			if isGTNH {
				mavenFn := maven.MavenFilename(mod.Name, v.VersionTag)
				if mavenFn != v.Filename {
					add(mavenFn, mod, v)
				}
			}
		}
	}
	return idx
}

// LatestVersion returns the latest non-prerelease version tag for a mod.
func (db *AssetsDB) LatestVersion(modName string) (string, error) {
	entry := db.LookupMod(modName)
	if entry == nil {
		return "", fmt.Errorf("mod %q not found in assets DB", modName)
	}

	if entry.LatestVersion != "" {
		return entry.LatestVersion, nil
	}

	// Fallback: find the first non-prerelease version
	for _, v := range entry.Versions {
		if !v.Prerelease {
			return v.VersionTag, nil
		}
	}

	return "", fmt.Errorf("no stable version found for mod %q", modName)
}

// ResolveDownload finds the download URL and filename for a mod at a specific version.
// Returns the download URL, filename, and whether it's a GitHub API URL (needs auth for private repos).
func (db *AssetsDB) ResolveDownload(modName, version string) (url, filename string, isGitHubAPI bool, err error) {
	entry := db.LookupMod(modName)
	if entry == nil {
		return "", "", false, fmt.Errorf("mod %q not found in assets DB", modName)
	}

	for _, v := range entry.Versions {
		if v.VersionTag == version {
			dl := v.DownloadURL
			isAPI := strings.HasPrefix(dl, "https://api.github.com/")

			if isAPI {
				// Prefer browser_download_url for public repos (no auth needed)
				return v.BrowserDownloadURL, v.Filename, true, nil
			}
			return dl, v.Filename, false, nil
		}
	}

	return "", "", false, fmt.Errorf("version %q not found for mod %q", version, modName)
}

// ResolveDownloadWithAuth returns the GitHub API URL for authenticated download.
func (db *AssetsDB) ResolveDownloadWithAuth(modName, version string) (apiURL, filename string, err error) {
	entry := db.LookupMod(modName)
	if entry == nil {
		return "", "", fmt.Errorf("mod %q not found in assets DB", modName)
	}

	for _, v := range entry.Versions {
		if v.VersionTag == version {
			return v.DownloadURL, v.Filename, nil
		}
	}

	return "", "", fmt.Errorf("version %q not found for mod %q", version, modName)
}

// SHA256 returns the catalog's hash for a mod version, or "" when unknown.
func (db *AssetsDB) SHA256(modName, version string) string {
	entry := db.LookupMod(modName)
	if entry == nil {
		return ""
	}
	for _, v := range entry.Versions {
		if v.VersionTag == version {
			return v.SHA256
		}
	}
	return ""
}

// versionSource returns where a mod version is hosted, or "" when unknown.
func (e *AssetEntry) versionSource(version string) string {
	for _, v := range e.Versions {
		if v.VersionTag == version {
			return v.Source
		}
	}
	return ""
}

// IsGTNHRelease reports whether a mod version comes from a GTNewHorizons GitHub repo.
func (db *AssetsDB) IsGTNHRelease(modName, version string) bool {
	entry := db.LookupMod(modName)
	return entry != nil && strings.HasPrefix(entry.versionSource(version), githubSourcePrefix+"gtnewhorizons/")
}

// LatestFromPinnedSource returns the highest version hosted at the same source
// as pinned, and never one below it. Returns pinned when its source is unknown.
func (db *AssetsDB) LatestFromPinnedSource(modName, pinned string, allowPre bool) string {
	entry := db.LookupMod(modName)
	if entry == nil {
		return pinned
	}
	source := entry.versionSource(pinned)
	if source == "" {
		return pinned
	}
	// Versions are sorted newest first, so reaching pinned means nothing is newer.
	for _, v := range entry.Versions {
		if v.VersionTag == pinned {
			break
		}
		if v.Source == source && (allowPre || !v.Prerelease && !semver.IsPreRelease(v.VersionTag)) {
			return v.VersionTag
		}
	}
	return pinned
}

// LatestNonPreVersion returns the latest non-prerelease version tag for a mod,
// filtering out both the Prerelease flag and "-pre" suffixed version tags.
func (db *AssetsDB) LatestNonPreVersion(modName string) (string, error) {
	entry := db.LookupMod(modName)
	if entry == nil {
		return "", fmt.Errorf("mod %q not found in assets DB", modName)
	}

	for _, v := range entry.Versions {
		if !v.Prerelease && !semver.IsPreRelease(v.VersionTag) {
			return v.VersionTag, nil
		}
	}

	return "", fmt.Errorf("no stable non-pre version found for mod %q", modName)
}

// LatestAnyConfigVersion returns the highest config version tag, including pre-releases.
// Returns empty string if no versions exist.
func (db *AssetsDB) LatestAnyConfigVersion() string {
	if len(db.Config.Versions) == 0 {
		return ""
	}
	return db.Config.Versions[0].VersionTag
}

// LatestNonPreConfigVersion returns the latest non-prerelease config version tag,
// filtering out both the Prerelease flag and "-pre" suffixed version tags.
// Returns empty string if no non-prerelease version is found.
func (db *AssetsDB) LatestNonPreConfigVersion() string {
	for _, v := range db.Config.Versions {
		if !v.Prerelease && !semver.IsPreRelease(v.VersionTag) {
			return v.VersionTag
		}
	}
	return ""
}

// ResolveConfigDownload finds the download URL for a config version.
func (db *AssetsDB) ResolveConfigDownload(configVersion string) (url, filename string, isGitHubAPI bool, err error) {
	for _, v := range db.Config.Versions {
		if v.VersionTag == configVersion {
			dl := v.DownloadURL
			isAPI := strings.HasPrefix(dl, "https://api.github.com/")
			if isAPI {
				return v.BrowserDownloadURL, v.Filename, true, nil
			}
			return dl, v.Filename, false, nil
		}
	}
	return "", "", false, fmt.Errorf("config version %q not found in assets DB", configVersion)
}

// ResolveConfigDownloadWithAuth returns the GitHub API URL for authenticated config download.
func (db *AssetsDB) ResolveConfigDownloadWithAuth(configVersion string) (apiURL, filename string, err error) {
	for _, v := range db.Config.Versions {
		if v.VersionTag == configVersion {
			return v.DownloadURL, v.Filename, nil
		}
	}
	return "", "", fmt.Errorf("config version %q not found in assets DB", configVersion)
}
