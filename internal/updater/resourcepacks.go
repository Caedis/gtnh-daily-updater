package updater

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/caedis/gtnh-daily-updater/internal/config"
	"github.com/caedis/gtnh-daily-updater/internal/fileutil"
	"github.com/caedis/gtnh-daily-updater/internal/github"
	"github.com/caedis/gtnh-daily-updater/internal/logging"
	"github.com/caedis/gtnh-daily-updater/internal/semver"
)

const packUpdateAsset = "gtnh-pack-update.json"

var (
	packVersionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+(?:\.[0-9]+)?$`)
	githubNamePattern  = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.-]*$`)
	// Matches "v2.1" and "2.10.X", but not sizes like "32x".
	descriptionVersionPattern = regexp.MustCompile(`(?i)v?[0-9]+(?:\.(?:[0-9]+|x))+`)
)

// packRelease holds the version fields shared by pack.mcmeta and gtnh-pack-update.json.
type packRelease struct {
	Schema      int    `json:"schema"`
	Version     string `json:"pack_version"`
	GameVersion string `json:"pack_game_version"`
}

// packUpdater is the gtnh_resource_pack_updater section of pack.mcmeta.
// See https://github.com/GTNewHorizons/GTNHLib/blob/master/docs/resource-packs.md
type packUpdater struct {
	packRelease
	Source struct {
		Type  string `json:"type"`
		Owner string `json:"owner"`
		Repo  string `json:"repo"`
	} `json:"source"`
}

type packMeta struct {
	Pack struct {
		Description any `json:"description"`
	} `json:"pack"`
	Updater *packUpdater `json:"gtnh_resource_pack_updater"`
}

// variant is the description without versions; it tells apart the ZIPs of one release.
func (m *packMeta) variant() string {
	return descriptionVersionPattern.ReplaceAllString(fmt.Sprint(m.Pack.Description), "")
}

func (r packRelease) supports(gameLine string) bool {
	return slices.ContainsFunc(strings.Split(r.GameVersion, ";"), func(line string) bool {
		return strings.EqualFold(strings.TrimSpace(line), gameLine)
	})
}

// updates reports whether r should replace installed. Authors may re-upload a
// version only to add a GTNH version, so an equal version can qualify too.
func (r packRelease) updates(installed packRelease, gameLine string) bool {
	if !r.supports(gameLine) {
		return false
	}
	cmp := semver.Compare(r.Version, installed.Version)
	return cmp > 0 || cmp == 0 && !installed.supports(gameLine)
}

// UpdateResourcePacks updates only the resource packs, for the installed GTNH version.
func UpdateResourcePacks(ctx context.Context, opts Options) error {
	state, err := loadAndLogState(opts.InstanceDir)
	if err != nil {
		return err
	}
	if !strings.EqualFold(state.Side, "client") {
		return fmt.Errorf("resource packs are only supported on client instances, this is a %s", state.Side)
	}
	opts.ResourcePacks = true
	if errs := refreshResourcePacks(ctx, opts, config.GameDir(opts.InstanceDir), state.Side, state.ConfigVersion); len(errs) > 0 {
		return fmt.Errorf("%d resource pack update(s) failed, see the warnings above", len(errs))
	}
	return nil
}

// refreshResourcePacks updates installed resource pack ZIPs that declare a GTNHLib update source.
func refreshResourcePacks(ctx context.Context, opts Options, gameDir, side, configVersion string) []error {
	if !opts.ResourcePacks || !strings.EqualFold(side, "client") {
		return nil
	}
	logging.Infoln("Checking resource packs...")
	dir := filepath.Join(gameDir, "resourcepacks")
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		err = nil
	}
	var checked, updated int
	var errs []error
	warn := func(err error) {
		logging.Infof("  Warning: %v\n", err)
		errs = append(errs, err)
	}
	if err != nil {
		warn(fmt.Errorf("resource packs: %w", err))
		return errs
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(name), ".zip") {
			continue
		}
		path := filepath.Join(dir, name)
		meta, err := readPackFile(path)
		if err != nil {
			logging.Debugf("Verbose: resource pack %s: %v\n", name, err)
			continue
		}
		if meta.Updater == nil {
			continue
		}
		checked++
		changed, err := refreshResourcePack(ctx, opts, gameDir, path, meta, configVersion)
		if err != nil {
			warn(fmt.Errorf("resource pack %s: update failed: %w", name, err))
		}
		if changed {
			updated++
		}
	}
	logging.Infof("  Resource packs: %d checked, %d updated, %d failed\n", checked, updated, len(errs))
	return errs
}

// refreshResourcePack reports whether it replaced the pack.
func refreshResourcePack(ctx context.Context, opts Options, gameDir, path string, installed *packMeta, configVersion string) (bool, error) {
	updater := installed.Updater
	source := updater.Source
	if updater.Schema != 1 || source.Type != "github_releases" {
		return false, fmt.Errorf("unsupported updater schema %d or source %q", updater.Schema, source.Type)
	}
	// The names go into a GitHub API URL.
	if !githubNamePattern.MatchString(source.Owner) || !githubNamePattern.MatchString(source.Repo) {
		return false, fmt.Errorf("invalid GitHub repository %q", source.Owner+"/"+source.Repo)
	}
	if !packVersionPattern.MatchString(updater.Version) {
		return false, fmt.Errorf("invalid pack_version %q", updater.Version)
	}
	version := configGameVersionPattern.FindStringSubmatch(configVersion)
	if version == nil {
		return false, fmt.Errorf("cannot determine GTNH version from config tag %q", configVersion)
	}
	gameLine := version[1] + ".X"

	lookupCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	latest, assets, err := findPackRelease(lookupCtx, source.Owner+"/"+source.Repo, opts.GithubToken, gameLine)
	if err != nil {
		return false, err
	}
	name := filepath.Base(path)
	if latest == nil {
		logging.Debugf("Verbose: resource pack %s: no release for GTNH %s\n", name, gameLine)
		return false, nil
	}
	if !latest.updates(updater.packRelease, gameLine) {
		return false, nil
	}
	asset, err := pickPackAsset(lookupCtx, assets, installed.variant())
	if err != nil {
		return false, fmt.Errorf("version %s: %w", latest.Version, err)
	}

	logging.Infof("Updating resource pack %s (%s -> %s)...\n", name, updater.Version, latest.Version)
	hash, _ := strings.CutPrefix(asset.Digest, "sha256:")
	data, err := fetchReleaseZIP(ctx, opts, gameDir, source.Repo, asset, hash)
	if err != nil {
		return false, err
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return false, err
	}
	meta, err := readPackMeta(archive)
	if err != nil {
		return false, err
	}
	// Otherwise the next run would download the same file again.
	if meta.Updater == nil || !meta.Updater.updates(updater.packRelease, gameLine) {
		return false, fmt.Errorf("pack.mcmeta in %s does not match release version %s for GTNH %s", asset.Name, latest.Version, gameLine)
	}

	newName := fileutil.SanitizeFilename(asset.Name)
	if err := replacePack(gameDir, path, newName, data); err != nil {
		return false, err
	}
	logging.Infof("  %s: updated\n", newName)
	return true, nil
}

// replacePack installs data as newName, enables it in place of the pack at path and removes that pack.
// A failure at any step leaves an enabled pack on disk.
func replacePack(gameDir, path, newName string, data []byte) error {
	oldName := filepath.Base(path)
	// Names differing only in case are the same file on Windows and macOS.
	if strings.EqualFold(oldName, newName) {
		return fileutil.WriteFileAtomic(path, data, 0644)
	}
	dest := filepath.Join(filepath.Dir(path), newName)
	existing, err := os.ReadFile(dest)
	switch {
	case os.IsNotExist(err):
		if err := fileutil.WriteFileAtomic(dest, data, 0644); err != nil {
			return err
		}
	case err != nil:
		return err
	case !bytes.Equal(existing, data):
		return fmt.Errorf("%s already exists with different contents", newName)
	}
	if err := renameEnabledPack(filepath.Join(gameDir, "options.txt"), oldName, newName); err != nil {
		return fmt.Errorf("updating options.txt: %w", err)
	}
	return os.Remove(path)
}

// renameEnabledPack replaces oldName in the resourcePacks list of options.txt, keeping its position.
func renameEnabledPack(optionsPath, oldName, newName string) error {
	optionsPath, err := filepath.EvalSymlinks(optionsPath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	info, err := os.Stat(optionsPath)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(optionsPath)
	if err != nil {
		return err
	}
	lines := bytes.SplitAfter(data, []byte("\n"))
	for i, line := range lines {
		value, ok := bytes.CutPrefix(line, []byte("resourcePacks:"))
		if !ok {
			continue
		}
		list := bytes.TrimRight(value, "\r\n")
		// Raw entries keep the other names byte for byte, whatever their encoding.
		var packs []json.RawMessage
		if err := json.Unmarshal(list, &packs); err != nil {
			return fmt.Errorf("invalid resourcePacks: %w", err)
		}
		indexOf := func(name string) int {
			return slices.IndexFunc(packs, func(raw json.RawMessage) bool {
				var s string
				return json.Unmarshal(raw, &s) == nil && s == name
			})
		}
		at := indexOf(oldName)
		if at < 0 {
			return nil
		}
		if indexOf(newName) >= 0 {
			packs = slices.Delete(packs, at, at+1)
		} else if packs[at], err = json.Marshal(newName); err != nil {
			return err
		}
		joined := make([][]byte, len(packs))
		for k, raw := range packs {
			joined[k] = raw
		}
		lines[i] = slices.Concat([]byte("resourcePacks:["), bytes.Join(joined, []byte(",")), []byte("]"), value[len(list):])
		return fileutil.WriteFileAtomic(optionsPath, bytes.Join(lines, nil), info.Mode().Perm())
	}
	return nil
}

// findPackRelease returns the newest release for gameLine, or nil if there is none.
// Like GTNHLib, it accepts pre-releases and checks the 10 latest releases.
func findPackRelease(ctx context.Context, repo, token, gameLine string) (*packRelease, []github.ReleaseAsset, error) {
	var releases []github.Release
	url := "https://api.github.com/repos/" + repo + "/releases?per_page=10"
	if err := github.FetchJSONPreferToken(ctx, url, token, &releases); err != nil {
		return nil, nil, fmt.Errorf("looking up %s releases: %w", repo, err)
	}
	slices.SortStableFunc(releases, func(a, b github.Release) int {
		return b.PublishedAt.Compare(a.PublishedAt)
	})
	for _, release := range releases {
		i := slices.IndexFunc(release.Assets, func(a github.ReleaseAsset) bool { return a.Name == packUpdateAsset })
		if release.Draft || i < 0 {
			continue
		}
		var latest packRelease
		if err := github.FetchJSON(ctx, release.Assets[i].BrowserDownloadURL, "", &latest); err != nil {
			return nil, nil, fmt.Errorf("fetching %s of %s: %w", packUpdateAsset, release.TagName, err)
		}
		if latest.Schema != 1 || !latest.supports(gameLine) {
			continue
		}
		if !packVersionPattern.MatchString(latest.Version) {
			return nil, nil, fmt.Errorf("release %s has invalid pack_version %q", release.TagName, latest.Version)
		}
		return &latest, release.Assets, nil
	}
	return nil, nil, nil
}

// pickPackAsset returns the only ZIP of a release, or the one matching variant.
func pickPackAsset(ctx context.Context, assets []github.ReleaseAsset, variant string) (github.ReleaseAsset, error) {
	var zips, matches []github.ReleaseAsset
	var names []string
	for _, asset := range assets {
		if strings.EqualFold(filepath.Ext(asset.Name), ".zip") && asset.BrowserDownloadURL != "" {
			zips = append(zips, asset)
			names = append(names, asset.Name)
		}
	}
	if len(zips) == 1 {
		return zips[0], nil
	}
	for _, asset := range zips {
		archive, err := openRemoteZIP(ctx, asset.BrowserDownloadURL)
		if err != nil {
			return github.ReleaseAsset{}, fmt.Errorf("reading %s: %w", asset.Name, err)
		}
		// Other ZIPs in a release need not be resource packs.
		if meta, err := readPackMeta(archive); err == nil && meta.variant() == variant {
			matches = append(matches, asset)
		}
	}
	if len(matches) != 1 {
		return github.ReleaseAsset{}, fmt.Errorf("%d of %d ZIPs match the installed pack's description (%s)", len(matches), len(zips), strings.Join(names, ", "))
	}
	return matches[0], nil
}

func readPackFile(path string) (*packMeta, error) {
	archive, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer archive.Close()
	return readPackMeta(&archive.Reader)
}

func readPackMeta(archive *zip.Reader) (*packMeta, error) {
	i := slices.IndexFunc(archive.File, func(f *zip.File) bool { return f.Name == "pack.mcmeta" })
	if i < 0 {
		return nil, errors.New("no pack.mcmeta")
	}
	file, err := archive.File[i].Open()
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("reading pack.mcmeta: %w", err)
	}
	var meta packMeta
	if err := json.Unmarshal(bytes.TrimPrefix(data, []byte("\ufeff")), &meta); err != nil {
		return nil, fmt.Errorf("invalid pack.mcmeta: %w", err)
	}
	return &meta, nil
}
