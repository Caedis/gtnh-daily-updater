package cmd

import (
	"context"
	"fmt"

	"github.com/caedis/gtnh-daily-updater/internal/logging"
	"github.com/caedis/gtnh-daily-updater/internal/profile"
	"github.com/caedis/gtnh-daily-updater/internal/updater"
	"github.com/spf13/cobra"
)

var (
	dryRunAll         bool
	forceAll          bool
	latestAll         bool
	concurrencyAll    int
	cacheDirAll       string
	noCacheAll        bool
	noVersionStampAll bool
	resourcePacksAll  bool
)

var updateAllCmdName = "update-all"

var updateAllCmd = &cobra.Command{
	Use:   updateAllCmdName + " <profile> [profile...]",
	Short: "Update multiple profiles sequentially, fetching each manifest mode and assets DB once",
	Args:  usageArgs(cobra.MinimumNArgs(1)),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		sharedByMode := make(map[string]*updater.SharedData)

		type profileResult struct {
			name   string
			result *updater.UpdateResult
			err    error
		}
		results := make([]profileResult, 0, len(args))

		var firstErr error
		for _, name := range args {
			p, err := profile.Load(name)
			if err != nil {
				results = append(results, profileResult{name: name, err: err})
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			if p.InstanceDir == nil {
				err := fmt.Errorf("profile %q has no instance-dir set", name)
				results = append(results, profileResult{name: name, err: err})
				if firstErr == nil {
					firstErr = err
				}
				continue
			}

			// Build options: CLI-flag-wins over profile values.
			opts := updater.Options{
				InstanceDir:   *p.InstanceDir,
				GithubToken:   getGithubToken(),
				CurseForgeKey: getCurseForgeKey(),
			}

			mode, modeErr := updater.DetectMode(*p.InstanceDir)
			if modeErr == nil {
				shared, ok := sharedByMode[mode]
				if !ok {
					logging.Infof("Fetching %s manifest and assets database (shared)...\n", mode)
					shared, err = updater.FetchSharedData(ctx, mode)
					if err != nil {
						results = append(results, profileResult{name: name, err: err})
						if firstErr == nil {
							firstErr = err
						}
						continue
					}
					sharedByMode[mode] = shared
				}
				opts.Shared = shared
			}

			if cmd.Flags().Changed("dry-run") {
				opts.DryRun = dryRunAll
			}
			if cmd.Flags().Changed("force") {
				opts.Force = forceAll
			}
			if cmd.Flags().Changed("latest") {
				opts.Latest = latestAll
			} else if p.Latest != nil {
				opts.Latest = *p.Latest
			}
			if cmd.Flags().Changed("concurrency") {
				opts.Concurrency = concurrencyAll
			} else if p.Concurrency != nil {
				opts.Concurrency = *p.Concurrency
			}
			if cmd.Flags().Changed("cache-dir") {
				opts.CacheDir = cacheDirAll
			} else if p.CacheDir != nil {
				opts.CacheDir = *p.CacheDir
			}
			if cmd.Flags().Changed("no-cache") {
				opts.NoCache = noCacheAll
			} else if p.NoCache != nil {
				opts.NoCache = *p.NoCache
			}
			if cmd.Flags().Changed("no-version-stamp") {
				opts.NoVersionStamp = noVersionStampAll
			} else if p.NoVersionStamp != nil {
				opts.NoVersionStamp = *p.NoVersionStamp
			}
			if cmd.Flags().Changed("resource-packs") {
				opts.ResourcePacks = resourcePacksAll
			} else if p.ResourcePacks != nil {
				opts.ResourcePacks = *p.ResourcePacks
			}

			// Per-profile verbose setting; CLI wins.
			profileVerbose := verbose
			if p.Verbose != nil && !cmd.Flags().Changed("verbose") {
				profileVerbose = *p.Verbose
			}
			logging.SetVerbose(profileVerbose)

			logging.Infof("\n=== Profile %q (%s) ===\n", name, *p.InstanceDir)

			res, runErr := updater.Run(ctx, opts)
			results = append(results, profileResult{name: name, result: res, err: runErr})
			if runErr != nil {
				logging.Infof("  Error: %v\n", runErr)
				if firstErr == nil {
					firstErr = runErr
				}
				continue
			}

			if dryRunAll || res.UpToDate {
				continue
			}

			logging.Infof("\nUpdate complete: %s\n", versionTransition(res.OldVersion, res.NewVersion))
			logging.Infof("  Mods: %d added, %d removed, %d updated, %d unchanged\n",
				res.Added, res.Removed, res.Updated, res.Unchanged)
			if res.ConfigUpdated {
				logging.Infof("  Pack configs: %s → %s\n", res.OldConfigVersion, res.NewConfigVersion)
			}
			if len(res.StampedFiles) > 0 {
				logging.Infof("  Version stamped into %d file(s)\n", len(res.StampedFiles))
			}
			if len(res.Skipped) > 0 {
				logging.Infof("  Skipped: %s\n", joinSkipped(res.Skipped))
			}
		}

		// Overall summary table.
		logging.Infoln("\n=== Summary ===")
		for _, r := range results {
			if r.err != nil {
				logging.Infof("  %-20s  ERROR  %v\n", r.name, r.err)
				continue
			}
			modsChanged := r.result.Added + r.result.Removed + r.result.Updated
			logging.Infof("  %-20s  OK     %s   %d updated\n",
				r.name, versionCell(r.result.OldVersion, r.result.NewVersion), modsChanged)
			if r.result.TranslationError != nil {
				logging.Infof("  %-20s  WARN   Translation: %v\n", r.name, r.result.TranslationError)
			}
			if r.result.DefaultQuestsError != nil {
				logging.Infof("  %-20s  WARN   %v\n", r.name, r.result.DefaultQuestsError)
			}
			if r.result.DefaultGuideError != nil {
				logging.Infof("  %-20s  WARN   %v\n", r.name, r.result.DefaultGuideError)
			}
			for _, err := range r.result.ResourcePackErrors {
				logging.Infof("  %-20s  WARN   %v\n", r.name, err)
			}
		}

		return firstErr
	},
}

func init() {
	updateAllCmd.Flags().BoolVar(&dryRunAll, "dry-run", false, "Show what would change without modifying anything")
	updateAllCmd.Flags().BoolVar(&forceAll, "force", false, "Force update even if already up to date")
	updateAllCmd.Flags().BoolVar(&latestAll, "latest", false, "Use latest non-pre versions for all mods instead of manifest-pinned versions")
	updateAllCmd.Flags().IntVar(&concurrencyAll, "concurrency", 6, "Number of concurrent downloads")
	updateAllCmd.Flags().StringVar(&cacheDirAll, "cache-dir", "", "Directory for caching downloaded mods (default: OS user cache dir + /gtnh-daily-updater/mods/)")
	updateAllCmd.Flags().BoolVar(&noCacheAll, "no-cache", false, "Disable download caching")
	updateAllCmd.Flags().BoolVar(&resourcePacksAll, "resource-packs", false, "Also update client resource packs that declare a GTNHLib update source")
	updateAllCmd.Flags().BoolVar(&noVersionStampAll, "no-version-stamp", false, "Do not write the pack version into config files, server.properties or instance.cfg")
	rootCmd.AddCommand(updateAllCmd)
}
