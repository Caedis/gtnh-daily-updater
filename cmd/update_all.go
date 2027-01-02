package cmd

import (
	"context"
	"errors"
	"fmt"

	"github.com/caedis/gtnh-daily-updater/internal/logging"
	"github.com/caedis/gtnh-daily-updater/internal/profile"
	"github.com/caedis/gtnh-daily-updater/internal/updater"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

var updateAllCmdName = "update-all"

var updateAllCmd = &cobra.Command{
	Use:   updateAllCmdName + " <profile> [profile...]",
	Short: "Update multiple profiles sequentially, fetching each manifest mode and assets DB once",
	Args:  usageArgs(cobra.MinimumNArgs(1)),
	RunE: func(cmd *cobra.Command, args []string) error {
		type profileResult struct {
			name   string
			result *updater.UpdateResult
			err    error
		}
		var results []profileResult
		var firstErr error
		sharedByMode := make(map[string]*updater.SharedData)
		for _, name := range args {
			result, err := updateProfile(context.Background(), cmd.Flags(), name, sharedByMode)
			results = append(results, profileResult{name, result, err})
			if firstErr == nil {
				firstErr = err
			}
		}

		logging.Infoln("\n=== Summary ===")
		for _, r := range results {
			if r.err != nil {
				logging.Infof("  %-20s  ERROR  %v\n", r.name, r.err)
				continue
			}
			modsChanged := r.result.Added + r.result.Removed + r.result.Updated
			logging.Infof("  %-20s  OK     %s   %d updated\n",
				r.name, versionCell(r.result.OldVersion, r.result.NewVersion), modsChanged)
			for _, err := range r.result.Warnings {
				logging.Infof("  %-20s  WARN   %v\n", r.name, err)
			}
		}

		return firstErr
	},
}

// updateProfile updates the instance of one profile. sharedByMode keeps fetched
// data for the next profiles.
func updateProfile(ctx context.Context, cli *pflag.FlagSet, name string, sharedByMode map[string]*updater.SharedData) (result *updater.UpdateResult, err error) {
	p, err := profile.Load(name)
	if err != nil {
		return nil, err
	}
	if p.InstanceDir == nil {
		return nil, fmt.Errorf("profile %q has no instance-dir set", name)
	}
	run, err := newProfileRun(cli, p)
	if err != nil {
		return nil, fmt.Errorf("profile %q: %w", name, err)
	}

	if mode, err := updater.DetectMode(*p.InstanceDir); err == nil {
		if sharedByMode[mode] == nil {
			logging.Infof("Fetching %s manifest and assets database (shared)...\n", mode)
			if sharedByMode[mode], err = updater.FetchSharedData(ctx, mode); err != nil {
				return nil, err
			}
		}
		run.opts.Shared = sharedByMode[mode]
	}

	logging.SetVerbose(run.verbose)
	defer logging.SetVerbose(verbose)
	if run.logFile != "" {
		if err := logging.SetOutputFile(run.logFile); err != nil {
			return nil, errors.Join(fmt.Errorf("opening log file %q: %w", run.logFile, err), logging.SetOutputFile(logFile))
		}
		defer func() { err = errors.Join(err, logging.SetOutputFile(logFile)) }()
	}

	logging.Infof("\n=== Profile %q (%s) ===\n", name, *p.InstanceDir)
	result, err = updater.Run(ctx, run.opts)
	if err != nil {
		logging.Infof("  Error: %v\n", err)
		return nil, err
	}
	printResult(result, run.opts.DryRun)
	return result, nil
}

func init() {
	// The values are read per profile by newProfileRun.
	addRunFlags(updateAllCmd.Flags(), &updater.Options{})
	rootCmd.AddCommand(updateAllCmd)
}
