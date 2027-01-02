package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"context"

	"github.com/caedis/gtnh-daily-updater/internal/globalconfig"
	"github.com/caedis/gtnh-daily-updater/internal/logging"
	"github.com/caedis/gtnh-daily-updater/internal/modrinth"
	"github.com/caedis/gtnh-daily-updater/internal/paths"
	"github.com/caedis/gtnh-daily-updater/internal/profile"
	"github.com/caedis/gtnh-daily-updater/internal/selfupdate"
	"github.com/spf13/cobra"
)

var version = "dev"

var (
	instanceDir   string
	installSide   string
	mode          string
	githubToken   string
	curseforgeKey string
	profileName   string
	verbose       bool
	logFile       string
)

var rootCmd = &cobra.Command{
	Use:           "gtnh-daily-updater",
	Short:         "Update tool for GTNH daily builds",
	Long:          "Automatically update GregTech: New Horizons daily modpack builds, including mod downloads and config merging.",
	Version:       version,
	SilenceUsage:  true,
	SilenceErrors: true,
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		// Apply profile defaults for flags not explicitly set by the user.
		if profileName != "" {
			p, err := profile.Load(profileName)
			if err != nil {
				return err
			}
			if p.InstanceDir != nil && !cmd.Flags().Changed("instance-dir") {
				instanceDir = *p.InstanceDir
			}
			if p.Side != nil && !cmd.Flags().Changed("side") {
				installSide = *p.Side
			}
			if p.Mode != nil && !cmd.Flags().Changed("mode") {
				mode = *p.Mode
			}
			if p.Concurrency != nil && !cmd.Flags().Changed("concurrency") {
				concurrency = *p.Concurrency
			}
			if p.Latest != nil && !cmd.Flags().Changed("latest") {
				latest = *p.Latest
			}
			if p.CacheDir != nil && !cmd.Flags().Changed("cache-dir") {
				cacheDir = *p.CacheDir
			}
			if p.NoCache != nil && !cmd.Flags().Changed("no-cache") {
				noCache = *p.NoCache
			}
			if p.NoVersionStamp != nil && !cmd.Flags().Changed("no-version-stamp") {
				noVersionStamp = *p.NoVersionStamp
			}
			if p.ResourcePacks != nil && !cmd.Flags().Changed("resource-packs") {
				resourcePacks = *p.ResourcePacks
			}
			if p.Verbose != nil && !cmd.Flags().Changed("verbose") {
				verbose = *p.Verbose
			}
			if p.LogFile != nil && !cmd.Flags().Changed("log-file") {
				logFile = *p.LogFile
			}
		}

		// Expand a leading "~" in path flags; a quoted "~/..." argument is
		// never expanded by the shell and would otherwise be treated as a
		// literal directory name relative to the working directory.
		expandFlagPaths()

		if logFile == "" {
			if logsDir, err := paths.LogsDir(); err == nil {
				logFile = filepath.Join(logsDir, time.Now().Format("2006-01-02_15-04-05")+".log")
			}
		}

		logging.SetVerbose(verbose)
		if err := logging.SetOutputFile(logFile); err != nil {
			return fmt.Errorf("opening log file %q: %w", logFile, err)
		}

		maybeCheckForUpdate(cmd)
		return nil
	},
}

// maybeCheckForUpdate runs the startup self-update check. It is intentionally
// best-effort and silent on failure. Only run on init, install and the update commands.
func maybeCheckForUpdate(cmd *cobra.Command) {
	selfupdate.CleanupOldExe()

	if cmd != nil && cmd.Name() != initCmdName && cmd.Name() != installCmdName && cmd.Name() != updateCmdName && cmd.Name() != updateAllCmdName && cmd.Name() != updateResourcePacksCmdName {
		return
	}

	cfg, _ := globalconfig.Load()
	if !cfg.AutoUpdateCheck {
		_ = globalconfig.WriteDefaultIfMissing()
		if p, err := globalconfig.Path(); err == nil {
			logging.Infof("Update check disabled. Set auto_update_check = true in %s to enable.\n", p)
		}
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	info, newer, err := selfupdate.CheckLatest(ctx, version, cfg.IncludePrereleases)
	if err != nil || !newer || info == nil {
		return
	}
	logging.Infof("Update available: %s → %s. Run `gtnh-daily-updater self-update` to install.\n", version, info.Tag)
}

func Execute() {
	err := rootCmd.Execute()
	closeErr := logging.Close()
	if closeErr != nil {
		fmt.Fprintf(os.Stderr, "Error closing log file: %v\n", closeErr)
		if err == nil {
			os.Exit(1)
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		if isUsageError(err) {
			if cmd, _, findErr := rootCmd.Find(os.Args[1:]); findErr == nil && cmd != nil {
				_ = cmd.Usage()
			} else {
				_ = rootCmd.Usage()
			}
		}
		os.Exit(1)
	}
}

func init() {
	modrinth.SetVersion(version)

	rootCmd.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		return wrapUsageError(err)
	})

	rootCmd.PersistentFlags().StringVarP(&instanceDir, "instance-dir", "d", ".", "Minecraft instance root directory")
	rootCmd.PersistentFlags().StringVar(&githubToken, "github-token", "", "GitHub token for private mod downloads (also reads GITHUB_TOKEN env)")
	rootCmd.PersistentFlags().StringVar(&curseforgeKey, "curseforge-key", "", "CurseForge API key for CurseForge extra mods (also reads CURSEFORGE_API_KEY env)")
	rootCmd.PersistentFlags().StringVar(&profileName, "profile", "", "Load a saved option profile by name")
	rootCmd.PersistentFlags().BoolVarP(&verbose, "verbose", "v", false, "Enable verbose logging")
	rootCmd.PersistentFlags().StringVar(&logFile, "log-file", "", "Write command output to a log file")
}

// expandFlagPaths expands a leading "~" in the path-valued global flags to the
// user's home directory. Shells only expand an unquoted "~", so a quoted
// argument like "~/.local/share" reaches the program literally.
func expandFlagPaths() {
	instanceDir = paths.ExpandTilde(instanceDir)
	logFile = paths.ExpandTilde(logFile)
	cacheDir = paths.ExpandTilde(cacheDir)
	cacheDirAll = paths.ExpandTilde(cacheDirAll)
}

func getGithubToken() string {
	if githubToken != "" {
		return githubToken
	}
	return os.Getenv("GITHUB_TOKEN")
}

func getCurseForgeKey() string {
	if curseforgeKey != "" {
		return curseforgeKey
	}
	return os.Getenv("CURSEFORGE_API_KEY")
}

type usageError struct {
	err error
}

func (e *usageError) Error() string {
	return e.err.Error()
}

func (e *usageError) Unwrap() error {
	return e.err
}

func wrapUsageError(err error) error {
	if err == nil {
		return nil
	}
	return &usageError{err: err}
}

func usageArgs(validate cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if validate == nil {
			return nil
		}
		if err := validate(cmd, args); err != nil {
			return wrapUsageError(err)
		}
		return nil
	}
}

func isUsageError(err error) bool {
	var ue *usageError
	if errors.As(err, &ue) {
		return true
	}

	msg := err.Error()
	return strings.HasPrefix(msg, "unknown command ")
}
