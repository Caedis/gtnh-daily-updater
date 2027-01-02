package cmd

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/caedis/gtnh-daily-updater/internal/assets"
	"github.com/caedis/gtnh-daily-updater/internal/config"
	"github.com/caedis/gtnh-daily-updater/internal/extras"
	"github.com/caedis/gtnh-daily-updater/internal/logging"
	"github.com/caedis/gtnh-daily-updater/internal/side"
	"github.com/spf13/cobra"
)

var (
	extraSource  string
	extraVersion string
	extraSide    string
	extraMatch   string
)

var extraCmd = &cobra.Command{
	Use:   "extra",
	Short: "Manage extra mods",
	Long:  "Add, remove, or list extra mods installed alongside the daily manifest.",
}

var extraAddCmd = &cobra.Command{
	Use:   "add [mod name]",
	Short: "Add an extra mod",
	Long: `Add a mod not in the daily manifest. Sources:
  - Default: looks up mod name in the GTNH assets database
  - --source github:Owner/Repo: downloads from GitHub releases
  - --source curseforge:12345: downloads latest release from CurseForge project
  - --source curseforge:12345@beta: latest beta-or-newer file (channel: release, beta, alpha; default release)
  - --source curseforge:12345/67890: downloads a specific CurseForge file
  - --source modrinth:slug-or-id: downloads latest release from Modrinth
  - --source modrinth:slug-or-id@beta: latest beta-or-newer version (channel: release, beta, alpha; default release)
  - --source modrinth:slug-or-id/versionID: downloads a specific Modrinth version
  - --source https://example.com/mod.jar: downloads from direct URL

When --source is github:Owner/Repo and the release contains multiple jars,
use --match <regex> to select the desired asset. The pattern must uniquely
match one .jar; on failure, the candidate jar names are listed so you can
refine. Anchor patterns (e.g. 'unlimited\.jar$') to avoid matching
'-dev', '-sources', or '-preshadow' variants.

Example: extra add journeymap --source github:TeamJM/journeymap-legacy --match 'unlimited\.jar$'

A same-name extra overrides the manifest entry — no need to exclude first.`,
	Args: usageArgs(cobra.ExactArgs(1)),
	RunE: func(cmd *cobra.Command, args []string) error {
		name := args[0]

		state, err := config.Load(instanceDir)
		if err != nil {
			return err
		}

		spec := config.ExtraModSpec{
			Version: extraVersion,
			Source:  extraSource,
			Match:   extraMatch,
		}
		normalizedSide, err := normalizeExtraSide(extraSide)
		if err != nil {
			return err
		}
		spec.Side = normalizedSide

		if err := extras.Check(spec); err != nil {
			return wrapUsageError(err)
		}
		if err := findExtra(context.Background(), name, spec); err != nil {
			return err
		}

		if state.ExtraMods == nil {
			state.ExtraMods = make(map[string]config.ExtraModSpec)
		}
		state.ExtraMods[name] = spec

		if err := state.Save(instanceDir); err != nil {
			return fmt.Errorf("saving state: %w", err)
		}

		logging.Infof("  Added extra mod: %s\n", name)
		return nil
	},
}

var extraRemoveCmd = &cobra.Command{
	Use:   "remove [mod names...]",
	Short: "Remove extra mods",
	Args:  usageArgs(cobra.MinimumNArgs(1)),
	RunE: func(cmd *cobra.Command, args []string) error {
		state, err := config.Load(instanceDir)
		if err != nil {
			return err
		}

		if state.ExtraMods == nil {
			state.ExtraMods = make(map[string]config.ExtraModSpec)
		}

		for _, name := range args {
			if _, exists := state.ExtraMods[name]; !exists {
				logging.Infof("  %s is not in the extra mods list\n", name)
				continue
			}
			delete(state.ExtraMods, name)
			if _, installed := state.Mods[name]; installed {
				logging.Infof("  %s — will be removed on next update\n", name)
			} else {
				logging.Infof("  %s — removed from extra mods\n", name)
			}
		}

		if err := state.Save(instanceDir); err != nil {
			return fmt.Errorf("saving state: %w", err)
		}
		return nil
	},
}

var extraListCmd = &cobra.Command{
	Use:   "list",
	Short: "List extra mods",
	RunE: func(cmd *cobra.Command, args []string) error {
		state, err := config.Load(instanceDir)
		if err != nil {
			return err
		}

		if len(state.ExtraMods) == 0 {
			logging.Infoln("No extra mods configured.")
			return nil
		}

		logging.Infoln("Extra mods:")
		for name, spec := range state.ExtraMods {
			source := "assets DB"
			if spec.Source != "" {
				source = spec.Source
			}
			version := spec.Version
			if version == "" {
				version = "latest"
			}
			logging.Infof("  - %s (source: %s, version: %s, side: %s)\n", name, source, version, spec.Side)
			if spec.Match != "" {
				logging.Infof("      match: %s\n", spec.Match)
			}
			if err := extras.Check(spec); err != nil {
				logging.Infof("      warning: %v\n", err)
			}
		}
		return nil
	},
}

func init() {
	extraAddCmd.Flags().StringVar(&extraSource, "source", "", "Mod source: github:Owner/Repo, curseforge:ID, modrinth:slug or a direct URL (default: assets DB)")
	extraAddCmd.Flags().StringVar(&extraVersion, "version", "", "Pin an assets DB mod or GitHub release tag (default: latest)")
	extraAddCmd.Flags().StringVar(&extraSide, "side", "", "Mod side: CLIENT, SERVER, or BOTH (default: BOTH)")
	extraAddCmd.Flags().StringVar(&extraMatch, "match", "", "Regex to select a specific .jar from a multi-asset GitHub release (requires --source github:...)")
	extraCmd.AddCommand(extraAddCmd)
	extraCmd.AddCommand(extraRemoveCmd)
	extraCmd.AddCommand(extraListCmd)
	rootCmd.AddCommand(extraCmd)
}

// findExtra checks that an extra can be found and shows what would be installed.
func findExtra(ctx context.Context, name string, spec config.ExtraModSpec) error {
	lookup := extras.Lookup{GithubToken: getGithubToken(), CurseForgeKey: getCurseForgeKey()}
	if spec.Source == "" {
		logging.Infoln("Fetching assets database...")
		db, err := assets.Fetch(ctx)
		if err != nil {
			return fmt.Errorf("fetching assets DB: %w", err)
		}
		lookup.DB = db
	}
	mod, err := extras.Find(ctx, name, spec, lookup)
	if errors.Is(err, extras.ErrNoCurseForgeKey) {
		logging.Infof("  Warning: not checked, set CURSEFORGE_API_KEY before running update\n")
		return nil
	}
	if err != nil {
		return fmt.Errorf("looking up %s: %w", name, err)
	}
	logging.Infof("  Found %s (version: %s)\n", mod.Download.Filename, mod.Version)
	return nil
}

func normalizeExtraSide(raw string) (string, error) {
	canonical := side.Parse(strings.TrimSpace(raw))
	if canonical == "" {
		return string(side.Both), nil
	}

	switch canonical {
	case side.Client, side.Server, side.Both, side.ClientJ9, side.ServerJ9, side.BothJ9:
		return string(canonical), nil
	default:
		return "", wrapUsageError(fmt.Errorf("invalid --side %q: must be CLIENT, SERVER, BOTH, CLIENT_JAVA9, SERVER_JAVA9, or BOTH_JAVA9", raw))
	}
}
