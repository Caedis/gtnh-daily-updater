package cmd

import (
	"context"
	"fmt"

	"github.com/caedis/gtnh-daily-updater/internal/updater"
	"github.com/spf13/cobra"
)

var configVersion string

var initCmdName = "init"

var initCmd = &cobra.Command{
	Use:   initCmdName,
	Short: "Initialize tracking for an existing GTNH installation",
	Long: `Scans the mods/ directory and matches jar filenames against the GTNH assets
database to determine what's currently installed.

The installed build and its config version are detected from the version the
pack stamps into its config files. Pass --config if that fails or is wrong
(e.g. "2.9.0-nightly-2026-02-10"). Config versions can be found at
<https://github.com/GTNewHorizons/GT-New-Horizons-Modpack/releases>
and they do not always match the date of the daily.

Use --mode experimental for experimental pack instances.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if installSide == "" {
			return wrapUsageError(fmt.Errorf("--side is required (client or server)"))
		}
		return updater.Init(context.Background(), instanceDir, installSide, configVersion, mode, getGithubToken())
	},
}

func init() {
	initCmd.Flags().StringVar(&configVersion, "config", "", "Current config version (e.g. 2.9.0-nightly-2026-02-10; default: detect from the instance)")
	initCmd.Flags().StringVar(&installSide, "side", "", "Install side: client or server")
	initCmd.Flags().StringVar(&mode, "mode", "", "Pack mode to use: daily or experimental (default: detect from the instance, or infer from --config)")
	rootCmd.AddCommand(initCmd)
}
