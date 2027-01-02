package updater

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/caedis/gtnh-daily-updater/internal/config"
	"github.com/caedis/gtnh-daily-updater/internal/diff"
	"github.com/caedis/gtnh-daily-updater/internal/gitconfigs"
	"github.com/caedis/gtnh-daily-updater/internal/github"
	"github.com/caedis/gtnh-daily-updater/internal/logging"
	"github.com/caedis/gtnh-daily-updater/internal/manifest"
	"github.com/caedis/gtnh-daily-updater/internal/modapply"
)

// Run performs the full update flow.
func Run(ctx context.Context, opts Options) (*UpdateResult, error) {
	opts = normalizeRunOptions(opts)
	logRunStart(opts)

	state, err := loadAndLogState(opts.InstanceDir)
	if err != nil {
		return nil, err
	}

	m, db, mode, err := resolveSharedData(ctx, state, opts.Shared)
	if err != nil {
		return nil, err
	}
	opts.AllowPreRelease = (mode == manifest.ModeExperimental)

	// Match user-supplied exclude/extra names to manifest casing so
	// `exclude add journeymap` matches manifest's "JourneyMap" entry.
	canonicalizeStateNames(state, m)

	gameDir := config.GameDir(opts.InstanceDir)
	modsDir := filepath.Join(gameDir, "mods")

	if err := refreshTrackedMods(state, db, m, modsDir); err != nil {
		return nil, err
	}

	resolvedExtras, extraDownloads, err := resolveConfiguredExtras(ctx, state, db, opts)
	if err != nil {
		return nil, err
	}

	computeOpts := &diff.ComputeOptions{ExcludeMods: state.ExcludeMods, ExtraMods: resolvedExtras}
	changes := diff.Compute(state, m, computeOpts)

	latestDownloads := make(map[string]resolvedExtra)
	if opts.Latest {
		resolveLatestVersions(ctx, db, changes, extraDownloads, latestDownloads, opts)
	}

	effectiveConfigVersion := m.Config
	if opts.Latest {
		if lv, err := github.FetchLatestReleaseTag(ctx, "GTNewHorizons/GT-New-Horizons-Modpack", opts.GithubToken, opts.AllowPreRelease); err == nil {
			effectiveConfigVersion = lv
		} else {
			logging.Debugf("Failed to fetch latest config version from GitHub (%v), falling back to assets DB\n", err)
			var lv string
			if opts.AllowPreRelease {
				lv = db.LatestAnyConfigVersion()
			} else {
				lv = db.LatestNonPreConfigVersion()
			}
			if lv != "" {
				effectiveConfigVersion = lv
			}
		}
	}

	added, removed, updated, unchanged := diff.Summary(changes)
	logging.Debugf("Verbose: diff summary added=%d removed=%d updated=%d unchanged=%d\n", added, removed, updated, unchanged)

	displayVersion := buildDisplayVersion(m, db, mode, effectiveConfigVersion, opts)
	// Instances updated before display versions were tracked have none stored;
	// show the config tag they do have.
	oldDisplay := state.DisplayVersion
	if oldDisplay == "" {
		oldDisplay = state.ConfigVersion
	}

	result := &UpdateResult{
		OldVersion:       oldDisplay,
		NewVersion:       displayVersion.Long,
		OldConfigVersion: state.ConfigVersion,
		NewConfigVersion: effectiveConfigVersion,
		Added:            added,
		Removed:          removed,
		Updated:          updated,
		Unchanged:        unchanged,
	}

	libraryVersion, updateLibrary := modapply.LibraryUpdate(opts.InstanceDir, state.Side, state.LauncherLibraryVersion, changes)

	if !opts.Force && !opts.DryRun && !updateLibrary && result.Added == 0 && result.Removed == 0 && result.Updated == 0 && state.ConfigVersion == effectiveConfigVersion {
		if gitconfigs.IsGitAvailable() {
			if err := gitconfigs.RecoverPendingUpdate(ctx, gameDir, state.ConfigVersion); err != nil {
				return nil, err
			}
		}
		result.UpToDate = true
		stampVersionIfNeeded(opts.InstanceDir, gameDir, displayVersion, opts, result)
		// Record the display version here too: this path never reaches
		// persistUpdatedState, so a pre-feature instance would otherwise stay on
		// the empty fallback forever despite having its configs re-stamped.
		recordDisplayVersionIfChanged(opts.InstanceDir, state, displayVersion.Long)
		if state.LauncherLibraryVersion != libraryVersion {
			state.LauncherLibraryVersion = libraryVersion
			if err := state.Save(opts.InstanceDir); err != nil {
				logging.Infof("  Warning: saving launcher library version failed: %v\n", err)
			}
		}
		logging.Infoln("Already up to date.")
		result.DefaultQuestsError = refreshDefaultQuests(ctx, opts, gameDir, state)
		result.DefaultGuideError = refreshDefaultGuide(ctx, opts, gameDir, state, effectiveConfigVersion)
		result.ResourcePackErrors = refreshResourcePacks(ctx, opts, gameDir, state.Side, effectiveConfigVersion)
		result.TranslationError = refreshDailyTranslation(ctx, opts, gameDir, mode, state, db)
		return result, nil
	}

	if opts.DryRun {
		printDryRun(changes)
		if updateLibrary {
			logging.Infof("  ~ lwjgl3ify launcher library -> %s\n", libraryVersion)
		}
		return result, nil
	}

	downloads, err := resolveDownloadsForChanges(ctx, changes, db, opts, extraDownloads, latestDownloads)
	if err != nil {
		return nil, err
	}
	applied, err := modapply.Apply(ctx, modapply.Request{
		InstanceDir:    opts.InstanceDir,
		GameDir:        gameDir,
		Side:           state.Side,
		Changes:        changes,
		Downloads:      downloads,
		Installed:      state.Mods,
		LibraryVersion: state.LauncherLibraryVersion,
		Concurrency:    opts.Concurrency,
		GithubToken:    opts.GithubToken,
		CacheDir:       resolveCacheDirectory(opts),
		OnProgress:     newProgressPrinter(),
	})
	if err != nil {
		return nil, err
	}
	// Saved before the config merge, so a failure there leaves the state matching mods/.
	state.Mods = applied.Mods
	state.LauncherLibraryVersion = applied.LibraryVersion
	if err := state.Save(opts.InstanceDir); err != nil {
		return nil, fmt.Errorf("saving state: %w", err)
	}

	if err := snapshotAndUpdateConfigsIfNeeded(ctx, state, gameDir, result, effectiveConfigVersion); err != nil {
		return nil, err
	}
	// After the config merge, which restores the pack's default version lines.
	stampVersionIfNeeded(opts.InstanceDir, gameDir, displayVersion, opts, result)
	if err := persistUpdatedState(opts.InstanceDir, state, m, mode, effectiveConfigVersion, displayVersion.Long, result); err != nil {
		return nil, err
	}
	result.DefaultQuestsError = refreshDefaultQuests(ctx, opts, gameDir, state)
	result.DefaultGuideError = refreshDefaultGuide(ctx, opts, gameDir, state, effectiveConfigVersion)
	result.ResourcePackErrors = refreshResourcePacks(ctx, opts, gameDir, state.Side, effectiveConfigVersion)
	result.TranslationError = refreshDailyTranslation(ctx, opts, gameDir, mode, state, db)

	return result, nil
}

func printDryRun(changes []diff.ModChange) {
	added, removed, updated, unchanged := diff.Summary(changes)
	logging.Infof("\nDry run - no changes made:\n")
	logging.Infof("  %d would be added, %d removed, %d updated, %d unchanged\n", added, removed, updated, unchanged)

	for _, c := range changes {
		switch c.Type {
		case diff.Added:
			logging.Infof("  + %s %s\n", c.Name, c.NewVersion)
		case diff.Removed:
			logging.Infof("  - %s %s\n", c.Name, c.OldVersion)
		case diff.Updated:
			logging.Infof("  ~ %s %s -> %s\n", c.Name, c.OldVersion, c.NewVersion)
		}
	}
}
