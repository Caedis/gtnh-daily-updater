package updater

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"time"

	"github.com/caedis/gtnh-daily-updater/internal/config"
	"github.com/caedis/gtnh-daily-updater/internal/fileutil"
	"github.com/caedis/gtnh-daily-updater/internal/gitconfigs"
	"github.com/caedis/gtnh-daily-updater/internal/logging"
)

// Init initializes tracking for an existing GTNH installation.
// It scans the mods/ directory and matches jar filenames against the assets DB
// to determine what's actually installed, rather than assuming the latest manifest.
// An empty configVersion is detected from the instance.
func Init(ctx context.Context, instanceDir, side, configVersion, mode, githubToken string) error {
	return initInstance(ctx, instanceDir, side, configVersion, mode, githubToken, true)
}

func initInstance(ctx context.Context, instanceDir, side, configVersion, mode, githubToken string, backup bool) error {
	if side != "client" && side != "server" {
		return fmt.Errorf("side must be 'client' or 'server'")
	}
	// Resolve game directory (mods/ and config/ location)
	gameDir := config.GameDir(instanceDir)

	// Load existing state to preserve exclude/extra settings if re-initializing
	existingState, _ := config.Load(instanceDir)

	if configVersion == "" {
		detected, detectedMode, err := detectConfigVersion(ctx, gameDir, existingState, githubToken)
		if err != nil {
			return fmt.Errorf("could not detect the config version, pass it with --config: %w", err)
		}
		configVersion = detected
		if mode == "" {
			mode = detectedMode
		}
		logging.Infof("Detected config version: %s\n", configVersion)
	}
	resolvedMode, err := resolveInitMode(configVersion, mode)
	if err != nil {
		return err
	}
	logging.Debugf("Verbose: init start instance=%q side=%s mode=%s config-version=%q\n", instanceDir, side, resolvedMode, configVersion)

	m, db, err := fetchManifestAndAssets(ctx, resolvedMode)
	if err != nil {
		return err
	}

	if backup {
		logging.Infoln("Backing up mods directory...")
		if err := backupModsDir(gameDir, instanceDir); err != nil {
			return fmt.Errorf("backing up mods: %w", err)
		}
	}

	logging.Infoln("Scanning mods directory...")
	modsDir := filepath.Join(gameDir, "mods")
	jars, err := listModJars(modsDir)
	if err != nil {
		return fmt.Errorf("scanning mods directory: %w", err)
	}
	filenameIdx := db.BuildFilenameIndex()
	mods := scanInstalledMods(jars, filenameIdx, m.Mods, side)
	logging.Debugf("Verbose: identified %d tracked mods from mods directory\n", len(mods))

	// Remove jar files for excluded mods
	if existingState != nil {
		canonicalizeStateNames(existingState, m)
		for _, name := range existingState.ExcludeMods {
			installed, ok := mods[name]
			if !ok {
				continue
			}
			if err := os.Remove(filepath.Join(modsDir, installed.Filename)); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("removing excluded mod %s: %w", name, err)
			}
			delete(mods, name)
			logging.Infof("  - Removed excluded mod %s (%s)\n", name, installed.Filename)
		}
	}

	// Collect unmatched jars for reporting
	var unmatched []string
	for _, jar := range jars {
		if name, _ := jarLookupName(path.Base(jar)); len(filenameIdx[name]) == 0 {
			unmatched = append(unmatched, jar)
		}
	}

	// Initialize git-backed config tracking
	if !gitconfigs.IsGitAvailable() {
		logging.Infoln("  Warning: git not found — skipping config tracking. Install git to enable this feature.")
	} else {
		logging.Infoln("Initializing config git repo...")
		if err := gitconfigs.Init(ctx, instanceDir, gameDir, side, configVersion, backup); err != nil {
			return fmt.Errorf("initializing config repo: %w", err)
		}
	}

	// We don't set ManifestDate so the next update will always detect changes
	state := &config.LocalState{
		Side:          side,
		Mode:          resolvedMode,
		ManifestDate:  "", // empty = force update on next run
		ConfigVersion: configVersion,
		Mods:          mods,
	}

	// Preserve exclude/extra settings from existing state
	if existingState != nil {
		state.ExcludeMods = existingState.ExcludeMods
		state.ExtraMods = existingState.ExtraMods
	}

	if err := state.Save(instanceDir); err != nil {
		return fmt.Errorf("saving state: %w", err)
	}
	logging.Debugf("Verbose: init state saved with excluded=%d extras=%d\n", len(state.ExcludeMods), len(state.ExtraMods))

	logging.Infof("\nInitialized: detected %d mods (%s side)\n", len(mods), side)
	logging.Infof("  Config version: %s\n", configVersion)
	if len(unmatched) > 0 {
		logging.Infof("  %d jars not recognized (user-added or unknown):\n", len(unmatched))
		for _, fn := range unmatched {
			logging.Infof("    - %s\n", fn)
		}
	}
	if len(state.ExcludeMods) > 0 {
		logging.Infof("  %d excluded mod(s) preserved\n", len(state.ExcludeMods))
	}
	if len(state.ExtraMods) > 0 {
		logging.Infof("  %d extra mod(s) preserved\n", len(state.ExtraMods))
	}
	logging.Infoln("\nRun 'update' to bring the instance up to date.")
	return nil
}

func backupModsDir(gameDir, instanceDir string) error {
	modsDir := filepath.Join(gameDir, "mods")
	if _, err := os.Stat(modsDir); os.IsNotExist(err) {
		return nil
	}
	backupDir := filepath.Join(instanceDir, ".gtnh-mods-backup-"+time.Now().Format("2006-01-02"))
	if err := os.RemoveAll(backupDir); err != nil {
		return fmt.Errorf("clearing old mods backup: %w", err)
	}
	logging.Infof("  Backed up mods to %s\n", backupDir)
	return fileutil.CopyDirExcluding(modsDir, backupDir)
}
