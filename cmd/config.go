package cmd

import (
	"context"

	stateconfig "github.com/caedis/gtnh-daily-updater/internal/config"
	"github.com/caedis/gtnh-daily-updater/internal/gitconfigs"
	"github.com/caedis/gtnh-daily-updater/internal/logging"
	"github.com/spf13/cobra"
)

var configDiffAll bool

var configCmd = &cobra.Command{
	Use:   "config",
	Short: "Inspect tracked pack file state",
}

var configDiffCmd = &cobra.Command{
	Use:   "diff [path]",
	Short: "Show tracked config file differences from the pack baseline",
	Long: `Compare tracked config files against the pack baseline using the git history
in the .gtnh-configs/ repository.

With a [path] argument, show the diff for that specific file.
Without arguments, shows git diff output of local changes vs. the pack baseline.`,
	Args: usageArgs(cobra.MaximumNArgs(1)),
	RunE: func(cmd *cobra.Command, args []string) error {
		state, err := stateconfig.Load(instanceDir)
		if err != nil {
			return err
		}

		var file string
		if len(args) == 1 {
			file = args[0]
		}
		out, err := gitconfigs.Diff(context.Background(), stateconfig.GameDir(instanceDir), state.ConfigVersion, file, configDiffAll)
		if err != nil {
			return err
		}

		if out == "" {
			logging.Infoln("No tracked file differences from pack baseline.")
			return nil
		}

		logging.Infoln(out)
		return nil
	},
}

func init() {
	configDiffCmd.Flags().BoolVar(&configDiffAll, "all", false, "Show full diff instead of --stat summary")

	configCmd.AddCommand(configDiffCmd)
	rootCmd.AddCommand(configCmd)
}
