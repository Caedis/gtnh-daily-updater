package updater

import (
	"context"
	"fmt"

	"github.com/caedis/gtnh-daily-updater/internal/config"
	"github.com/caedis/gtnh-daily-updater/internal/diff"
	"github.com/caedis/gtnh-daily-updater/internal/gitconfigs"
	"github.com/caedis/gtnh-daily-updater/internal/logging"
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

	plan, err := planUpdate(ctx, state, opts)
	if err != nil {
		return nil, err
	}
	m, db, mode, changes := plan.manifest, plan.db, plan.mode, plan.changes
	gameDir := config.GameDir(opts.InstanceDir)

	added, removed, updated, unchanged := diff.Summary(changes)
	logging.Debugf("Verbose: diff summary added=%d removed=%d updated=%d unchanged=%d\n", added, removed, updated, unchanged)

	result := &UpdateResult{
		OldVersion:       installedVersion(state),
		NewVersion:       plan.displayVersion.Long,
		OldConfigVersion: state.ConfigVersion,
		NewConfigVersion: plan.configVersion,
		Added:            added,
		Removed:          removed,
		Updated:          updated,
		Unchanged:        unchanged,
	}

	if !opts.Force && !opts.DryRun && plan.upToDate() {
		if gitconfigs.IsGitAvailable() {
			if err := gitconfigs.RecoverPendingUpdate(ctx, gameDir, state.ConfigVersion); err != nil {
				return nil, err
			}
		}
		result.UpToDate = true
		stampVersionIfNeeded(opts.InstanceDir, gameDir, plan.displayVersion, opts, result)
		// Record the display version here too: this path never reaches
		// persistUpdatedState, so a pre-feature instance would otherwise stay on
		// the empty fallback forever despite having its configs re-stamped.
		recordDisplayVersionIfChanged(opts.InstanceDir, state, plan.displayVersion.Long)
		if state.LauncherLibraryVersion != plan.libraryVersion {
			state.LauncherLibraryVersion = plan.libraryVersion
			if err := state.Save(opts.InstanceDir); err != nil {
				logging.Infof("  Warning: saving launcher library version failed: %v\n", err)
			}
		}
		logging.Infoln("Already up to date.")
		result.DefaultQuestsError = refreshDefaultQuests(ctx, opts, gameDir, state)
		result.DefaultGuideError = refreshDefaultGuide(ctx, opts, gameDir, state, plan.configVersion)
		result.ResourcePackErrors = refreshResourcePacks(ctx, opts, gameDir, state.Side, plan.configVersion)
		result.TranslationError = refreshDailyTranslation(ctx, opts, gameDir, mode, state, db)
		return result, nil
	}

	if opts.DryRun {
		printDryRun(changes)
		if plan.updateLibrary {
			logging.Infof("  ~ lwjgl3ify launcher library -> %s\n", plan.libraryVersion)
		}
		return result, nil
	}

	downloads, err := resolveDownloadsForChanges(ctx, changes, db, opts, plan.extraDownloads, plan.latestDownloads)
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

	if err := snapshotAndUpdateConfigsIfNeeded(ctx, state, gameDir, result, plan.configVersion); err != nil {
		return nil, err
	}
	// After the config merge, which restores the pack's default version lines.
	stampVersionIfNeeded(opts.InstanceDir, gameDir, plan.displayVersion, opts, result)
	if err := persistUpdatedState(opts.InstanceDir, state, m, mode, plan.configVersion, plan.displayVersion.Long, result); err != nil {
		return nil, err
	}
	result.DefaultQuestsError = refreshDefaultQuests(ctx, opts, gameDir, state)
	result.DefaultGuideError = refreshDefaultGuide(ctx, opts, gameDir, state, plan.configVersion)
	result.ResourcePackErrors = refreshResourcePacks(ctx, opts, gameDir, state.Side, plan.configVersion)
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
