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
	"github.com/spf13/pflag"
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
		if cmd.Name() == updateAllCmdName && profileName != "" {
			return wrapUsageError(fmt.Errorf("--profile does not work with %s, pass profile names as arguments", updateAllCmdName))
		}

		// Apply profile defaults for flags not explicitly set by the user.
		if profileName != "" {
			p, err := profile.Load(profileName)
			if err != nil {
				return err
			}
			if err := p.Apply(cmd.Flags()); err != nil {
				return fmt.Errorf("profile %q: %w", profileName, err)
			}
		}

		// Expand a leading "~" in path flags; a quoted "~/..." argument is
		// never expanded by the shell and would otherwise be treated as a
		// literal directory name relative to the working directory.
		if err := expandFlagPaths(cmd.Flags()); err != nil {
			return err
		}

		if logFile == "" {
			if logsDir, err := paths.LogsDir(); err == nil {
				now := time.Now()
				logFile = filepath.Join(logsDir, logging.FileName(now))
				logging.Prune(logsDir, now)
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

// pathFlags are the flags that hold a path.
var pathFlags = []string{"instance-dir", "log-file", "cache-dir"}

// expandFlagPaths expands a leading "~" in the path-valued flags to the
// user's home directory. Shells only expand an unquoted "~", so a quoted
// argument like "~/.local/share" reaches the program literally.
func expandFlagPaths(fs *pflag.FlagSet) error {
	for _, name := range pathFlags {
		if f := fs.Lookup(name); f != nil {
			if err := f.Value.Set(paths.ExpandTilde(f.Value.String())); err != nil {
				return err
			}
		}
	}
	return nil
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
