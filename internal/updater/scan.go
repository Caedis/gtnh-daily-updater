package updater

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/caedis/gtnh-daily-updater/internal/assets"
	"github.com/caedis/gtnh-daily-updater/internal/config"
	"github.com/caedis/gtnh-daily-updater/internal/fileutil"
	"github.com/caedis/gtnh-daily-updater/internal/logging"
	"github.com/caedis/gtnh-daily-updater/internal/manifest"
	"github.com/caedis/gtnh-daily-updater/internal/semver"
	"github.com/caedis/gtnh-daily-updater/internal/side"
)

// versionModsDir is the only folder inside mods/ that Forge loads jars from.
const versionModsDir = "1.7.10"

// listModJars returns the mod files Forge can load, disabled ones included, as
// slash-separated paths relative to modsDir. Files directly in it come first.
func listModJars(modsDir string) ([]string, error) {
	var jars []string
	for _, dir := range []string{"", versionModsDir} {
		entries, err := os.ReadDir(filepath.Join(modsDir, dir))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if _, ok := jarLookupName(e.Name()); ok && !e.IsDir() {
				jars = append(jars, path.Join(dir, e.Name()))
			}
		}
	}
	return jars, nil
}

// scanInstalledMods matches jars, as listed by listModJars, against the assets DB
// to determine what's actually installed. Returns a map of mod name to
// InstalledMod. Unmatched jars are silently skipped.
func scanInstalledMods(jars []string, filenameIdx map[string][]assets.FilenameMatch, manifestMods map[string]manifest.ModInfo, sideMode string) map[string]config.InstalledMod {
	mods := make(map[string]config.InstalledMod)
	for _, jar := range jars {
		lookup, _ := jarLookupName(path.Base(jar))
		matches := filenameIdx[lookup]
		if len(matches) == 0 {
			logging.Debugf("Verbose: unmatched jar skipped during scan: %s\n", jar)
			continue
		}

		// Pick the best match
		match := pickBestMatch(matches, manifestMods)

		// Use manifest side when available (more accurate than assets DB),
		// and filter using that effective side.
		modSide := match.Side
		if manifestInfo, ok := manifestMods[match.ModName]; ok {
			modSide = manifestInfo.Side
		}
		s := side.Parse(modSide)
		if !s.IncludedIn(sideMode) {
			logging.Debugf("Verbose: side-filtered mod skipped during scan: %s side=%s side-mode=%s\n", match.ModName, modSide, sideMode)
			continue
		}

		found := config.InstalledMod{
			Version:     match.Version,
			Filename:    jar,
			RawFilename: match.RawFilename,
			Side:        modSide,
		}
		if other, ok := mods[match.ModName]; ok {
			if !other.Disabled() && !found.Disabled() {
				logging.Infof("  Warning: %s is installed twice, remove one of: %s, %s\n", match.ModName, other.Filename, jar)
			}
			if !preferJar(found, other, manifestMods[match.ModName].Version) {
				continue
			}
		}
		mods[match.ModName] = found
		logging.Debugf("Verbose: scanned mod %s version=%s filename=%s side=%s\n", match.ModName, match.Version, jar, modSide)
	}
	return mods
}

// preferJar reports whether a should be tracked instead of b when both are jars
// of one mod: the enabled one, then the one at the wanted version, then the newer.
func preferJar(a, b config.InstalledMod, wanted string) bool {
	if a.Disabled() != b.Disabled() {
		return b.Disabled()
	}
	if (a.Version == wanted) != (b.Version == wanted) {
		return a.Version == wanted
	}
	return semver.Compare(a.Version, b.Version) > 0
}

// jarLookupName returns the assets-DB lookup key for an on-disk mod file. It
// accepts plain `.jar` files and `.jar.disabled` files, returning the
// underlying `.jar` name. The second return is false for any other file.
func jarLookupName(filename string) (string, bool) {
	name := strings.TrimSuffix(filename, config.DisabledSuffix)
	if filepath.Ext(name) != ".jar" {
		return "", false
	}
	return name, true
}

// pickBestMatch selects the best filename match when there are multiple candidates.
// It prefers mods that are in the current manifest.
func pickBestMatch(matches []assets.FilenameMatch, manifestMods map[string]manifest.ModInfo) assets.FilenameMatch {
	if len(matches) == 1 {
		return matches[0]
	}

	// Prefer matches that are in the manifest
	for _, m := range matches {
		if _, ok := manifestMods[m.ModName]; ok {
			return m
		}
	}

	// Fall back to first match
	return matches[0]
}

// buildVersionPattern constructs a case-insensitive regexp that matches any jar
// filename that looks like the same mod but at a different version. It replaces
// the first occurrence of the version string in the escaped filename with `.*`.
// Returns false when the version string does not appear in the filename.
func buildVersionPattern(filename, version string) (*regexp.Regexp, bool) {
	if version == "" || !strings.Contains(filename, version) {
		return nil, false
	}
	escaped := regexp.QuoteMeta(filename)
	escapedVer := regexp.QuoteMeta(version)
	patStr := strings.Replace(escaped, escapedVer, `.*`, 1)
	// Allow an optional trailing `.disabled` so manually disabled jars match too.
	return regexp.MustCompile(`(?i)^` + patStr + `(?:` + regexp.QuoteMeta(config.DisabledSuffix) + `)?$`), true
}

// versionPatternsForFilename builds version-wildcard patterns for both the raw
// filename and its sanitized on-disk form. Duplicate patterns (when the
// filename needs no sanitization) are collapsed.
func versionPatternsForFilename(filename, version string) []*regexp.Regexp {
	var patterns []*regexp.Regexp
	seen := make(map[string]bool)
	for _, fn := range []string{filename, fileutil.SanitizeFilename(filename)} {
		pat, ok := buildVersionPattern(fn, version)
		if !ok || seen[pat.String()] {
			continue
		}
		seen[pat.String()] = true
		patterns = append(patterns, pat)
	}
	return patterns
}

// matchesAny reports whether s matches any of the patterns.
func matchesAny(patterns []*regexp.Regexp, s string) bool {
	for _, pat := range patterns {
		if pat.MatchString(s) {
			return true
		}
	}
	return false
}

// detectStaleJars finds disk jars that belong to manifest mods not yet present
// in scannedMods. It compares each unresolved mod's expected filename pattern
// against unclaimed jars. Mods are processed in reverse alphabetical order so
// that more-specific names (e.g. "BuildCraftCompat") claim their jars before
// shorter prefix names (e.g. "buildcraft").
func detectStaleJars(
	manifestMods map[string]manifest.ModInfo,
	scannedMods map[string]config.InstalledMod,
	diskJars []string,
	db *assets.AssetsDB,
) map[string]config.InstalledMod {
	result := make(map[string]config.InstalledMod)

	// Collect manifest mods not yet accounted for in scannedMods.
	var unresolved []string
	for modName := range manifestMods {
		if _, found := scannedMods[modName]; !found {
			unresolved = append(unresolved, modName)
		}
	}
	if len(unresolved) == 0 {
		return result
	}

	// Reverse alpha order: longer/more-specific names claim jars first.
	slices.Sort(unresolved)
	slices.Reverse(unresolved)

	// Build the set of already-claimed jar filenames.
	claimedJars := make(map[string]bool, len(scannedMods))
	for _, installed := range scannedMods {
		if installed.Filename != "" {
			claimedJars[installed.Filename] = true
		}
	}

	for _, modName := range unresolved {
		info := manifestMods[modName]
		filename, ok := db.FilenameForVersion(modName, info.Version)
		if !ok {
			continue
		}
		// Match both the canonical filename and its sanitized on-disk form, so a
		// jar this tool wrote with a cross-OS-safe name is still recognized as
		// stale (and later removed/replaced) rather than left orphaned.
		patterns := versionPatternsForFilename(filename, info.Version)
		if len(patterns) == 0 {
			continue
		}
		for _, jar := range diskJars {
			if claimedJars[jar] {
				continue
			}
			if matchesAny(patterns, path.Base(jar)) {
				result[modName] = config.InstalledMod{
					Version:     "",
					Filename:    jar,
					RawFilename: filename,
					Side:        info.Side,
				}
				claimedJars[jar] = true
				logging.Debugf("Verbose: stale jar detected mod=%s raw=%s matched=%s\n", modName, filename, jar)
				break
			}
		}
	}

	return result
}
