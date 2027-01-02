package cmd

import (
	"context"

	"github.com/caedis/gtnh-daily-updater/internal/updater"
	"github.com/spf13/cobra"
)

var updateOpts updater.Options

var updateCmdName = "update"

var updateCmd = &cobra.Command{
	Use:   updateCmdName,
	Short: "Update mods and tracked pack files to the latest manifest build",
	RunE: func(cmd *cobra.Command, args []string) error {
		opts := updateOpts
		opts.InstanceDir = instanceDir
		opts.GithubToken = getGithubToken()
		opts.CurseForgeKey = getCurseForgeKey()

		result, err := updater.Run(context.Background(), opts)
		if err != nil {
			return err
		}
		printResult(result, opts.DryRun)
		return nil
	},
}

func init() {
	addRunFlags(updateCmd.Flags(), &updateOpts)
	rootCmd.AddCommand(updateCmd)
}
