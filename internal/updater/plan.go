package updater

import (
	"context"
	"path/filepath"

	"github.com/caedis/gtnh-daily-updater/internal/assets"
	"github.com/caedis/gtnh-daily-updater/internal/config"
	"github.com/caedis/gtnh-daily-updater/internal/diff"
	"github.com/caedis/gtnh-daily-updater/internal/downloader"
	"github.com/caedis/gtnh-daily-updater/internal/github"
	"github.com/caedis/gtnh-daily-updater/internal/logging"
	"github.com/caedis/gtnh-daily-updater/internal/manifest"
	"github.com/caedis/gtnh-daily-updater/internal/modapply"
	"github.com/caedis/gtnh-daily-updater/internal/versionstamp"
)

// updatePlan is everything that must change for an instance to match the target build.
type updatePlan struct {
	manifest *manifest.DailyManifest
	db       *assets.AssetsDB
	mode     string

	changes         []diff.ModChange
	extraDownloads  map[string]downloader.Download
	latestDownloads map[string]downloader.Download

	oldConfigVersion string
	configVersion    string
	displayVersion   versionstamp.DisplayVersion

	libraryVersion string
	updateLibrary  bool
}

// planUpdate compares the instance with the target build. It writes nothing to
// the instance, but updates state in memory to the mods found on disk and the
// manifest's name casing.
func planUpdate(ctx context.Context, state *config.LocalState, opts Options) (*updatePlan, error) {
	m, db, mode, err := resolveSharedData(ctx, state, opts.Shared)
	if err != nil {
		return nil, err
	}
	opts.AllowPreRelease = (mode == manifest.ModeExperimental)

	// Match user-supplied exclude/extra names to manifest casing so
	// `exclude add journeymap` matches manifest's "JourneyMap" entry.
	canonicalizeStateNames(state, m)

	modsDir := filepath.Join(config.GameDir(opts.InstanceDir), "mods")
	if err := refreshTrackedMods(state, db, m, modsDir); err != nil {
		return nil, err
	}

	resolvedExtras, extraDownloads, err := resolveConfiguredExtras(ctx, state, db, opts)
	if err != nil {
		return nil, err
	}

	p := &updatePlan{
		manifest:         m,
		db:               db,
		mode:             mode,
		changes:          diff.Compute(state, m, &diff.ComputeOptions{ExcludeMods: state.ExcludeMods, ExtraMods: resolvedExtras}),
		extraDownloads:   extraDownloads,
		latestDownloads:  make(map[string]downloader.Download),
		oldConfigVersion: state.ConfigVersion,
		configVersion:    m.Config,
	}
	if opts.Latest {
		resolveLatestVersions(ctx, db, p.changes, extraDownloads, p.latestDownloads, opts)
		p.configVersion = latestConfigVersion(ctx, m, db, opts)
	}
	p.displayVersion = buildDisplayVersion(m, db, mode, p.configVersion, opts)
	p.libraryVersion, p.updateLibrary = modapply.LibraryUpdate(opts.InstanceDir, state.Side, state.LauncherLibraryVersion, p.changes)
	return p, nil
}

// upToDate reports whether the instance already matches the target build.
func (p *updatePlan) upToDate() bool {
	added, removed, updated, _ := diff.Summary(p.changes)
	return added+removed+updated == 0 && !p.updateLibrary && p.configVersion == p.oldConfigVersion
}

// latestConfigVersion returns the newest config tag for --latest, or the
// manifest's when none can be found.
func latestConfigVersion(ctx context.Context, m *manifest.DailyManifest, db *assets.AssetsDB, opts Options) string {
	version, err := github.FetchLatestReleaseTag(ctx, "GTNewHorizons/GT-New-Horizons-Modpack", opts.GithubToken, opts.AllowPreRelease)
	if err == nil {
		return version
	}
	logging.Debugf("Failed to fetch latest config version from GitHub (%v), falling back to assets DB\n", err)
	if opts.AllowPreRelease {
		version = db.LatestAnyConfigVersion()
	} else {
		version = db.LatestNonPreConfigVersion()
	}
	if version == "" {
		return m.Config
	}
	return version
}

// installedVersion is the pack version shown for what is installed. Instances
// from before display versions were tracked only have a config tag.
func installedVersion(state *config.LocalState) string {
	if state.DisplayVersion != "" {
		return state.DisplayVersion
	}
	return state.ConfigVersion
}
