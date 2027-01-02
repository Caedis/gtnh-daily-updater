package cmd

import (
	"context"

	"github.com/caedis/gtnh-daily-updater/internal/updater"
	"github.com/spf13/cobra"
)

var updateResourcePacksCmdName = "update-resource-packs"

var updateResourcePacksCmd = &cobra.Command{
	Use:   updateResourcePacksCmdName,
	Short: "Update only client resource packs that declare a GTNHLib update source",
	Args:  usageArgs(cobra.NoArgs),
	RunE: func(cmd *cobra.Command, args []string) error {
		return updater.UpdateResourcePacks(context.Background(), updater.Options{
			InstanceDir: instanceDir,
			GithubToken: getGithubToken(),
			CacheDir:    cacheDir,
			NoCache:     noCache,
		})
	},
}

func init() {
	updateResourcePacksCmd.Flags().StringVar(&cacheDir, "cache-dir", "", "Directory for caching downloads (default: OS user cache dir + /gtnh-daily-updater/mods/)")
	updateResourcePacksCmd.Flags().BoolVar(&noCache, "no-cache", false, "Disable download caching")
	rootCmd.AddCommand(updateResourcePacksCmd)
}
