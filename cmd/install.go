package cmd

import (
	"context"
	"fmt"

	"github.com/caedis/gtnh-daily-updater/internal/manifest"
	"github.com/caedis/gtnh-daily-updater/internal/updater"
	"github.com/spf13/cobra"
)

var (
	installJava8 bool
	installDaily uint
	installName  string
)

var installCmdName = "install"

var installCmd = &cobra.Command{
	Use:   installCmdName,
	Short: "Install a daily build into a new instance",
	Long: `Downloads the latest build, or the one given with --daily, from
<https://github.com/GTNewHorizons/GTNH-Daily-Builds/releases>, extracts it into
--instance-dir and initializes tracking, so no separate 'init' is needed.

--instance-dir must be empty or not exist yet. For Prism/MultiMC clients, use a
new folder inside the launcher's instances folder.`,
	Args: usageArgs(cobra.NoArgs),
	RunE: func(cmd *cobra.Command, args []string) error {
		if installSide == "" {
			return wrapUsageError(fmt.Errorf("--side is required (client or server)"))
		}
		// A profile can set the mode.
		if m, err := manifest.ParseMode(mode); err != nil {
			return err
		} else if m != manifest.ModeDaily {
			return fmt.Errorf("only daily builds can be installed, not %s", m)
		}
		return updater.Install(context.Background(), updater.InstallOptions{
			InstanceDir: instanceDir,
			Side:        installSide,
			Java8:       installJava8,
			Daily:       int(installDaily),
			Name:        installName,
			GithubToken: getGithubToken(),
		})
	},
}

func init() {
	installCmd.Flags().StringVar(&installSide, "side", "", "Install side: client or server")
	installCmd.Flags().BoolVar(&installJava8, "java8", false, "Install the Java 8 build instead of the Java 17+ one")
	installCmd.Flags().UintVar(&installDaily, "daily", 0, "Run number of the daily to install, e.g. 933 (default: latest)")
	installCmd.Flags().StringVar(&installName, "name", "", "Instance name shown in Prism/MultiMC, client only (default: the pack version)")
	rootCmd.AddCommand(installCmd)
}
