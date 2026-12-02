package updater

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/caedis/gtnh-daily-updater/internal/config"
	"github.com/caedis/gtnh-daily-updater/internal/downloader"
	"github.com/caedis/gtnh-daily-updater/internal/fileutil"
	"github.com/caedis/gtnh-daily-updater/internal/gitconfigs"
	"github.com/caedis/gtnh-daily-updater/internal/github"
	"github.com/caedis/gtnh-daily-updater/internal/logging"
)

var errIncompatibleGuide = errors.New("incompatible guide")

var guideReleaseURL = "https://api.github.com/repos/GTNewHorizons/GTNH-Guide-Pack/releases/latest"

// guideRelease is the guide ZIP of a release and the GTNH version it targets.
type guideRelease struct {
	tag         string
	asset       github.ReleaseAsset
	gameVersion string
}

func refreshDefaultGuide(ctx context.Context, opts Options, gameDir string, state *config.LocalState, configVersion string) error {
	if !strings.EqualFold(state.Side, "client") {
		return nil
	}
	guide, err := latestGuide(ctx, opts.GithubToken, opts.Shared)
	tag, asset := guide.tag, guide.asset
	if err == nil {
		err = checkGuideCompatibility(guide.gameVersion, configVersion)
	}
	if errors.Is(err, errIncompatibleGuide) {
		logging.Infof("  DefaultGuide.zip (%s): skipped, %v\n", tag, err)
		return nil
	}
	if err != nil {
		err = fmt.Errorf("DefaultGuide.zip (%s): update failed: %w", tag, err)
		logging.Infof("  Warning: %v\n", err)
		return err
	}
	expectedHash, ok := strings.CutPrefix(asset.Digest, "sha256:")
	if !ok {
		expectedHash = ""
	}

	dest := filepath.Join(gameDir, filepath.FromSlash(gitconfigs.DefaultGuidePath))
	installedHash := expectedHash
	if installedHash == "" && state.DefaultGuideRelease == tag {
		installedHash = state.DefaultGuideSHA256
	}
	if !opts.Force && installedHash != "" {
		if file, err := os.Open(dest); err == nil {
			hash := sha256.New()
			_, err := io.Copy(hash, file)
			file.Close()
			if err == nil && strings.EqualFold(fmt.Sprintf("%x", hash.Sum(nil)), installedHash) {
				return nil
			}
		}
	}

	logging.Infof("Updating DefaultGuide.zip from GTNH-Guide-Pack %s...\n", tag)
	data, err := fetchDefaultGuide(ctx, opts, gameDir, asset, expectedHash)
	hash := fmt.Sprintf("%x", sha256.Sum256(data))
	if err == nil {
		err = os.MkdirAll(filepath.Dir(dest), 0755)
	}
	if err == nil {
		err = fileutil.WriteFileAtomic(dest, data, 0644)
	}
	if err != nil {
		err = fmt.Errorf("DefaultGuide.zip (%s): update failed: %w", tag, err)
		logging.Infof("  Warning: %v\n", err)
		return err
	}

	state.DefaultGuideRelease = tag
	state.DefaultGuideSHA256 = hash
	if err := state.Save(opts.InstanceDir); err != nil {
		err = fmt.Errorf("DefaultGuide.zip (%s): installed, but could not save state: %w", tag, err)
		logging.Infof("  Warning: %v\n", err)
		return err
	}
	logging.Infof("  DefaultGuide.zip (%s): updated\n", tag)
	return nil
}

// latestGuide returns the Latest guide release, reusing a lookup already made for shared.
func latestGuide(ctx context.Context, token string, shared *SharedData) (*guideRelease, error) {
	if shared != nil && shared.guide != nil {
		return shared.guide, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	guide, err := fetchLatestGuide(ctx, token)
	if err == nil && shared != nil {
		shared.guide = guide
	}
	return guide, err
}

// fetchLatestGuide also returns the release tag on errors past the release lookup.
func fetchLatestGuide(ctx context.Context, token string) (*guideRelease, error) {
	guide := &guideRelease{tag: "latest"}
	var release github.Release
	if err := github.FetchJSON(ctx, guideReleaseURL, token, &release); err != nil {
		return guide, fmt.Errorf("looking up latest GTNH-Guide-Pack release: %w", err)
	}
	if release.TagName == "" {
		return guide, fmt.Errorf("GTNH-Guide-Pack release has no tag")
	}
	guide.tag = release.TagName
	var metadataURL string
	for _, asset := range release.Assets {
		if asset.Name == "gtnh-pack-update.json" {
			metadataURL = asset.BrowserDownloadURL
			continue
		}
		if !strings.HasPrefix(asset.Name, "GTNH-Guide-Pack-") || !strings.HasSuffix(asset.Name, ".zip") || asset.BrowserDownloadURL == "" {
			continue
		}
		if guide.asset.BrowserDownloadURL != "" {
			return guide, fmt.Errorf("GTNH-Guide-Pack release has multiple guide ZIPs")
		}
		guide.asset = asset
	}
	if guide.asset.BrowserDownloadURL == "" {
		return guide, fmt.Errorf("GTNH-Guide-Pack release has no guide ZIP")
	}
	if metadataURL == "" {
		return guide, fmt.Errorf("GTNH-Guide-Pack release has no gtnh-pack-update.json")
	}
	var metadata struct {
		GameVersion string `json:"pack_game_version"`
	}
	if err := github.FetchJSON(ctx, metadataURL, "", &metadata); err != nil {
		return guide, fmt.Errorf("fetching guide compatibility: %w", err)
	}
	guide.gameVersion = metadata.GameVersion
	return guide, nil
}

var configGameVersionPattern = regexp.MustCompile(`^([0-9]+\.[0-9]+)\.([0-9]+)(?:$|[-+])`)
var guideGameVersionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.(?:[0-9]+|x)$`)

func checkGuideCompatibility(gameVersion, configVersion string) error {
	version := configGameVersionPattern.FindStringSubmatch(configVersion)
	target := strings.ToLower(strings.TrimSpace(gameVersion))
	if !guideGameVersionPattern.MatchString(target) {
		return fmt.Errorf("invalid guide pack_game_version %q", gameVersion)
	}
	if version == nil {
		return fmt.Errorf("cannot determine GTNH version from config tag %q", configVersion)
	}
	if target != version[1]+".x" && target != version[1]+"."+version[2] {
		return fmt.Errorf("%w: guide targets GTNH %s, selected config is %s", errIncompatibleGuide, gameVersion, configVersion)
	}
	return nil
}

// fetchDefaultGuide downloads and validates the guide ZIP, retrying and caching like mod jars.
func fetchDefaultGuide(ctx context.Context, opts Options, gameDir string, asset github.ReleaseAsset, expectedHash string) ([]byte, error) {
	stage, err := os.MkdirTemp(gameDir, ".guide-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)

	// The hash in the name keeps a re-uploaded asset from hitting a stale cache entry.
	dl := downloader.Download{URL: asset.BrowserDownloadURL, ModName: "GTNH-Guide-Pack", Filename: asset.Name}
	cacheDir := ""
	if expectedHash != "" {
		dl.Filename = expectedHash + "-" + asset.Name
		dl.ExpectedHash = expectedHash
		dl.HashAlgo = "sha256"
		cacheDir = resolveCacheDirectory(opts)
	}
	if result := downloader.Run(ctx, []downloader.Download{dl}, stage, 1, "", cacheDir, nil)[0]; result.Err != nil {
		return nil, result.Err
	}

	path := filepath.Join(stage, fileutil.SanitizeFilename(dl.Filename))
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	const maxGuideBytes = 256 << 20
	if info.Size() > maxGuideBytes {
		return nil, fmt.Errorf("guide ZIP exceeds %d MiB", maxGuideBytes>>20)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading guide ZIP: %w", err)
	}
	guide, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("invalid guide ZIP: %w", err)
	}
	if len(guide.File) == 0 {
		return nil, fmt.Errorf("guide ZIP is empty")
	}
	return data, nil
}
