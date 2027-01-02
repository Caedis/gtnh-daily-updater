package updater

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/caedis/gtnh-daily-updater/internal/config"
	"github.com/caedis/gtnh-daily-updater/internal/downloader"
	"github.com/caedis/gtnh-daily-updater/internal/fileutil"
	"github.com/caedis/gtnh-daily-updater/internal/github"
	"github.com/caedis/gtnh-daily-updater/internal/logging"
	"github.com/caedis/gtnh-daily-updater/internal/manifest"
	"github.com/caedis/gtnh-daily-updater/internal/versionstamp"
)

var dailyReleasesURL = "https://api.github.com/repos/GTNewHorizons/GTNH-Daily-Builds/releases?per_page=100"

var dailyTagPattern = regexp.MustCompile(`^daily-\d{4}-\d{2}-\d{2}\+(\d+)$`)

// installStagingDir holds the download and extracted files until they are complete.
const installStagingDir = ".gtnh-install-tmp"

// InstallOptions selects the daily build to install and where it goes.
type InstallOptions struct {
	InstanceDir string
	Side        string
	Java8       bool
	Daily       int    // run number, 0 for the latest
	Name        string // name shown in Prism/MultiMC, empty keeps the pack's
	GithubToken string
}

// Install downloads a daily build into an empty instance directory and
// initializes tracking for it.
func Install(ctx context.Context, opts InstallOptions) error {
	instanceDir, side := opts.InstanceDir, opts.Side
	if side != "client" && side != "server" {
		return fmt.Errorf("side must be 'client' or 'server'")
	}
	name := strings.TrimSpace(opts.Name)
	if name != "" && side != "client" {
		return errors.New("an instance name can only be set for clients")
	}
	if strings.ContainsFunc(name, unicode.IsControl) {
		return errors.New("the instance name cannot contain line breaks or control characters")
	}
	if err := unpackDaily(ctx, opts); err != nil {
		return err
	}
	if name != "" {
		if err := versionstamp.SetInstanceName(instanceDir, name); err != nil {
			return fmt.Errorf("setting the instance name: %w", err)
		}
	}
	if opts.Java8 {
		// Java 8 builds ship without lwjgl3ify, but the manifest lists it. Init keeps the exclude.
		state := config.LocalState{Side: side, ExcludeMods: []string{"lwjgl3ify"}}
		if err := state.Save(instanceDir); err != nil {
			return err
		}
	}
	if err := initInstance(ctx, instanceDir, side, "", manifest.ModeDaily, opts.GithubToken, false); err != nil {
		return fmt.Errorf("the build was installed to %s, but tracking it failed (run 'init' to retry): %w", instanceDir, err)
	}
	return nil
}

func unpackDaily(ctx context.Context, opts InstallOptions) error {
	instanceDir := opts.InstanceDir
	entries, err := os.ReadDir(instanceDir)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, e := range entries {
		// An interrupted install leaves its staging directory behind.
		if e.Name() != installStagingDir {
			return fmt.Errorf("%s is not empty; install needs a new or empty --instance-dir", instanceDir)
		}
	}

	logging.Infoln("Looking up daily builds...")
	var releases []github.Release
	if err := github.FetchJSONPreferToken(ctx, dailyReleasesURL, opts.GithubToken, &releases); err != nil {
		return fmt.Errorf("fetching daily builds: %w", err)
	}
	asset := findDailyAsset(releases, opts.Side, opts.Java8, opts.Daily)
	if asset == nil {
		if opts.Daily != 0 {
			return fmt.Errorf("daily %d not found for the selected side and Java version; old builds get deleted, see <https://github.com/GTNewHorizons/GTNH-Daily-Builds/releases>", opts.Daily)
		}
		return errors.New("no daily build found for the selected side and Java version")
	}

	staging := filepath.Join(instanceDir, installStagingDir)
	if err := os.RemoveAll(staging); err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	files := filepath.Join(staging, "files")
	if err := os.MkdirAll(files, 0o755); err != nil {
		return err
	}

	logging.Infof("Downloading %s...\n", asset.Name)
	dl := downloader.Download{URL: asset.BrowserDownloadURL, Filename: asset.Name}
	if sha, ok := strings.CutPrefix(asset.Digest, "sha256:"); ok {
		dl.HashAlgo, dl.ExpectedHash = "sha256", sha
	}
	if err := downloader.Run(ctx, []downloader.Download{dl}, staging, 1, "", "", newProgressPrinter())[0].Err; err != nil {
		return err
	}

	logging.Infoln("Extracting...")
	if err := extractBuild(filepath.Join(staging, fileutil.SanitizeFilename(asset.Name)), files); err != nil {
		return fmt.Errorf("extracting %s: %w", asset.Name, err)
	}
	extracted, err := os.ReadDir(files)
	if err != nil {
		return err
	}
	for _, e := range extracted {
		if err := os.Rename(filepath.Join(files, e.Name()), filepath.Join(instanceDir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

// findDailyAsset picks the ZIP for side and Java version from the build numbered
// daily, or from the newest build that has one when daily is 0.
func findDailyAsset(releases []github.Release, side string, java8 bool, daily int) *github.ReleaseAsset {
	variant := "-server-java"
	if side == "client" {
		variant = "-mmcprism-java"
	}
	if java8 {
		variant += "8.zip"
	} else {
		// The upper Java version in the name changes over time.
		variant += "17"
	}

	var best *github.ReleaseAsset
	bestCount := -1
	for _, rel := range releases {
		m := dailyTagPattern.FindStringSubmatch(rel.TagName)
		if m == nil {
			continue
		}
		count, err := strconv.Atoi(m[1])
		if err != nil || count <= bestCount || daily != 0 && count != daily {
			continue
		}
		for i, a := range rel.Assets {
			if strings.Contains(a.Name, variant) && strings.HasSuffix(a.Name, ".zip") {
				best, bestCount = &rel.Assets[i], count
				break
			}
		}
	}
	return best
}

// extractBuild unpacks a build into dest. Client ZIPs wrap the instance in a
// folder, which is dropped.
func extractBuild(zipPath, dest string) error {
	archive, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer archive.Close()

	root := "."
	for _, f := range archive.File {
		if path.Base(f.Name) == "instance.cfg" && strings.Count(f.Name, "/") == 1 {
			root = path.Dir(f.Name)
			break
		}
	}
	files, err := fs.Sub(archive, root)
	if err != nil {
		return err
	}
	// CopyFS refuses paths outside dest and keeps the start scripts executable.
	return os.CopyFS(dest, files)
}
