package cmd

import (
	"context"

	"github.com/caedis/gtnh-daily-updater/internal/updater"
	"github.com/spf13/cobra"
)

var resourcePackOpts updater.Options

var updateResourcePacksCmdName = "update-resource-packs"

var updateResourcePacksCmd = &cobra.Command{
	Use:   updateResourcePacksCmdName,
	Short: "Update only client resource packs that declare a GTNHLib update source",
	Args:  usageArgs(cobra.NoArgs),
	RunE: func(cmd *cobra.Command, args []string) error {
		opts := resourcePackOpts
		opts.InstanceDir = instanceDir
		opts.GithubToken = getGithubToken()
		return updater.UpdateResourcePacks(context.Background(), opts)
	},
}

func init() {
	addCacheFlags(updateResourcePacksCmd.Flags(), &resourcePackOpts)
	rootCmd.AddCommand(updateResourcePacksCmd)
}
