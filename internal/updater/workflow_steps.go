package updater

import (
	"context"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/caedis/gtnh-daily-updater/internal/assets"
	"github.com/caedis/gtnh-daily-updater/internal/config"
	"github.com/caedis/gtnh-daily-updater/internal/diff"
	"github.com/caedis/gtnh-daily-updater/internal/downloader"
	"github.com/caedis/gtnh-daily-updater/internal/extras"
	"github.com/caedis/gtnh-daily-updater/internal/gitconfigs"
	"github.com/caedis/gtnh-daily-updater/internal/logging"
	"github.com/caedis/gtnh-daily-updater/internal/manifest"
	"github.com/caedis/gtnh-daily-updater/internal/paths"
	"github.com/caedis/gtnh-daily-updater/internal/versionstamp"
)

func normalizeRunOptions(opts Options) Options {
	if opts.Concurrency < 1 {
		opts.Concurrency = 6
	}
	return opts
}

func logRunStart(opts Options) {
	logging.Debugf(
		"Verbose: update start instance=%q dry-run=%t force=%t latest=%t concurrency=%d no-cache=%t cache-dir=%q github-token=%t curseforge-key=%t\n",
		opts.InstanceDir,
		opts.DryRun,
		opts.Force,
		opts.Latest,
		opts.Concurrency,
		opts.NoCache,
		opts.CacheDir,
		opts.GithubToken != "",
		opts.CurseForgeKey != "",
	)
}

func loadAndLogState(instanceDir string) (*config.LocalState, error) {
	state, err := config.Load(instanceDir)
	if err != nil {
		return nil, err
	}
	logging.Debugf(
		"Verbose: loaded state side=%s mode=%s manifest-date=%q config=%s display=%q mods=%d excluded=%d extras=%d\n",
		state.Side,
		resolveMode(state),
		state.ManifestDate,
		state.ConfigVersion,
		state.DisplayVersion,
		len(state.Mods),
		len(state.ExcludeMods),
		len(state.ExtraMods),
	)
	return state, nil
}

func fetchAndLogManifest(ctx context.Context, mode string) (*manifest.DailyManifest, error) {
	logging.Infof("Fetching latest %s manifest...\n", mode)
	m, err := manifest.Fetch(ctx, mode)
	if err != nil {
		return nil, fmt.Errorf("fetching manifest: %w", err)
	}
	logging.Debugf(
		"Verbose: fetched manifest version=%s updated=%s config=%s mods=%d\n",
		m.Version,
		m.LastUpdated,
		m.Config,
		len(m.Mods),
	)
	return m, nil
}

func fetchAndLogAssetsDB(ctx context.Context) (*assets.AssetsDB, error) {
	logging.Infoln("Fetching assets database...")
	db, err := assets.Fetch(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetching assets DB: %w", err)
	}
	logging.Debugf("Verbose: assets DB loaded mods=%d config-versions=%d\n", len(db.Mods), len(db.Config.Versions))
	return db, nil
}

func fetchManifestAndAssets(ctx context.Context, mode string) (*manifest.DailyManifest, *assets.AssetsDB, error) {
	m, err := fetchAndLogManifest(ctx, mode)
	if err != nil {
		return nil, nil, err
	}
	db, err := fetchAndLogAssetsDB(ctx)
	if err != nil {
		return nil, nil, err
	}
	if err := m.ResolveNames(db.NameForID); err != nil {
		return nil, nil, err
	}
	return m, db, nil
}

// FetchSharedData fetches the manifest and assets DB that can be reused
// across multiple sequential profile updates to save bandwidth.
func FetchSharedData(ctx context.Context, mode string) (*SharedData, error) {
	parsedMode, err := manifest.ParseMode(mode)
	if err != nil {
		return nil, err
	}

	m, db, err := fetchManifestAndAssets(ctx, parsedMode)
	if err != nil {
		return nil, err
	}
	return &SharedData{Manifest: m, AssetsDB: db, Mode: parsedMode}, nil
}

func resolveSharedData(ctx context.Context, state *config.LocalState, shared *SharedData) (*manifest.DailyManifest, *assets.AssetsDB, string, error) {
	mode := resolveMode(state)
	if shared != nil && shared.Manifest != nil && shared.AssetsDB != nil {
		sharedMode, err := manifest.ParseMode(shared.Mode)
		if err != nil {
			sharedMode = manifest.ModeDaily
		}
		if sharedMode == mode {
			return shared.Manifest, shared.AssetsDB, mode, nil
		}
	}
	m, db, err := fetchManifestAndAssets(ctx, mode)
	if err != nil {
		return nil, nil, "", err
	}
	return m, db, mode, nil
}

func refreshTrackedMods(state *config.LocalState, db *assets.AssetsDB, m *manifest.DailyManifest, modsDir string) error {
	logging.Infoln("Scanning mods directory...")
	allManifestMods := m.Mods

	jars, err := listModJars(modsDir)
	if err != nil {
		return fmt.Errorf("scanning mods directory: %w", err)
	}
	// Excluded mods are included, so diff can mark them as Removed and their jars
	// get deleted.
	scannedMods := scanInstalledMods(jars, db.BuildFilenameIndex(), allManifestMods, state.Side)

	// Don't preserve an old mod identity if its jar was already claimed by
	// another identity during the scan, e.g. after a manifest mod rename.
	claimedFiles := make(map[string]bool, len(scannedMods))
	for _, installed := range scannedMods {
		if installed.Filename != "" {
			claimedFiles[installed.Filename] = true
		}
	}

	// Preserve previously tracked mods when their recorded jar still exists on
	// disk but scan couldn't identify them. This covers versions fetched via
	// --latest that are newer than the assets DB index.
	for _, modName := range slices.Sorted(maps.Keys(state.Mods)) {
		installed := state.Mods[modName]
		if _, already := scannedMods[modName]; already {
			continue
		}
		if installed.Filename == "" || !slices.Contains(jars, installed.Filename) {
			continue
		}
		if claimedFiles[installed.Filename] {
			continue
		}

		scannedMods[modName] = installed
		claimedFiles[installed.Filename] = true
	}

	// Detect stale jars: manifest mods still unresolved that have a renamed or
	// custom-version jar on disk. Pattern-match their expected filename against
	// unclaimed disk jars so they can be replaced later.
	maps.Copy(scannedMods, detectStaleJars(allManifestMods, scannedMods, jars, db))

	state.Mods = scannedMods
	logging.Debugf("Verbose: scanned installed mods=%d\n", len(scannedMods))
	return nil
}

// resolveConfiguredExtras looks up the version and download of each extra mod.
// An installed extra that cannot be looked up stays at its version.
func resolveConfiguredExtras(ctx context.Context, state *config.LocalState, db *assets.AssetsDB, opts Options) (map[string]diff.ResolvedExtraMod, map[string]downloader.Download, error) {
	resolved := make(map[string]diff.ResolvedExtraMod)
	downloads := make(map[string]downloader.Download)
	if len(state.ExtraMods) == 0 {
		return resolved, downloads, nil
	}

	logging.Infof("Resolving %d extra mod(s)...\n", len(state.ExtraMods))
	lookup := extras.Lookup{DB: db, GithubToken: opts.GithubToken, CurseForgeKey: opts.CurseForgeKey, Latest: opts.Latest}
	var failed []string
	for _, name := range slices.Sorted(maps.Keys(state.ExtraMods)) {
		spec := state.ExtraMods[name]
		mod, err := extras.Find(ctx, name, spec, lookup)
		if err != nil {
			// Stale jars have no version.
			installed := state.Mods[name].Version
			if installed == "" {
				failed = append(failed, fmt.Sprintf("%s (%v)", name, err))
				continue
			}
			logging.Infof("  Warning: extra mod %s stays at %s, looking it up failed: %v\n", name, installed, err)
			mod = extras.Mod{Version: installed}
		}
		side := spec.Side
		if side == "" {
			side = "BOTH"
		}
		resolved[name] = diff.ResolvedExtraMod{Version: mod.Version, Side: side}
		// Kept extras are listed too, so --latest leaves them alone.
		downloads[name] = mod.Download
	}
	if len(failed) > 0 {
		return nil, nil, fmt.Errorf("failed to resolve extra mods: %s", strings.Join(failed, "; "))
	}
	return resolved, downloads, nil
}

// resolveDownloadsForChanges returns the download of each added or updated mod by name.
func resolveDownloadsForChanges(ctx context.Context, changes []diff.ModChange, db *assets.AssetsDB, opts Options, extraDownloads, latestDownloads map[string]downloader.Download) (map[string]downloader.Download, error) {
	downloads := make(map[string]downloader.Download)
	var unresolved []string

	for _, c := range changes {
		if c.Type != diff.Added && c.Type != diff.Updated {
			continue
		}
		dl, err := resolveModDownload(ctx, db, c.Name, c.NewVersion, opts.GithubToken, extraDownloads, latestDownloads)
		if err != nil {
			unresolved = append(unresolved, fmt.Sprintf("%s (%v)", c.Name, err))
			continue
		}
		downloads[c.Name] = dl
		logging.Debugf(
			"Verbose: resolved download mod=%s version=%s filename=%s url=%s github-api=%t\n",
			c.Name,
			c.NewVersion,
			dl.Filename,
			dl.URL,
			dl.IsGitHubAPI,
		)
	}
	if len(unresolved) > 0 {
		return nil, fmt.Errorf("failed to resolve download URLs for: %s", strings.Join(unresolved, ", "))
	}

	return downloads, nil
}

func resolveCacheDirectory(opts Options) string {
	cacheDir := ""
	if !opts.NoCache {
		cacheDir = opts.CacheDir
		if cacheDir == "" {
			if d, err := paths.ModsCacheDir(); err == nil {
				cacheDir = d
			}
		}
		if cacheDir != "" {
			if err := os.MkdirAll(cacheDir, 0o755); err != nil {
				logging.Infof("  Warning: could not create cache dir %s: %v (continuing without cache)\n", cacheDir, err)
				cacheDir = ""
			}
		}
	}
	logging.Debugf("Verbose: cache directory=%q\n", cacheDir)
	return cacheDir
}

func snapshotAndUpdateConfigsIfNeeded(ctx context.Context, state *config.LocalState, gameDir string, result *UpdateResult, configVersion string) error {
	if !gitconfigs.IsGitAvailable() {
		logging.Infof("  Warning: git not found — skipping config snapshot/update.\n")
		return nil
	}
	repoDir := gitconfigs.ConfigRepoDir(gameDir)
	if _, err := os.Stat(repoDir); os.IsNotExist(err) {
		if state.ConfigVersion != configVersion {
			logging.Infof("  Warning: config update skipped — run 'init' and pass the last known config version that was used to `--config`\n")
			result.ConfigSkipped = true
		}
		return nil
	}

	logging.Infoln("Saving local config changes...")
	if err := gitconfigs.Snapshot(ctx, gameDir, state.Side, state.ConfigVersion); err != nil {
		return fmt.Errorf("snapshotting configs: %w", err)
	}

	// Only apply pack update if config version changed
	if state.ConfigVersion == configVersion {
		return nil
	}

	logging.Infoln("Updating configs...")
	// state.ConfigVersion is still the previously applied version here (it is
	// advanced to configVersion later, in persistUpdatedState).
	if err := gitconfigs.ApplyUpdate(ctx, gameDir, state.Side, state.ConfigVersion, configVersion); err != nil {
		return fmt.Errorf("applying config update: %w", err)
	}
	result.ConfigUpdated = true
	return nil
}

// persistUpdatedState records the build the instance is now on. The installed
// mods are saved earlier, as soon as they are applied.
func persistUpdatedState(instanceDir string, state *config.LocalState, m *manifest.DailyManifest, mode, configVersion, displayVersion string, result *UpdateResult) error {
	if !result.ConfigSkipped {
		state.ConfigVersion = configVersion
		state.DisplayVersion = displayVersion
	}
	state.ManifestDate = m.LastUpdated
	state.Mode = mode

	if err := state.Save(instanceDir); err != nil {
		return fmt.Errorf("saving state: %w", err)
	}
	logging.Debugf("Verbose: saved state with mode=%s manifest-date=%s config=%s display=%s\n", state.Mode, state.ManifestDate, state.ConfigVersion, state.DisplayVersion)

	return nil
}

// recordDisplayVersionIfChanged saves state.DisplayVersion when it differs
// from displayVersion. Used on the already-up-to-date path, where configs get
// re-stamped every run but persistUpdatedState never runs — without this an
// instance predating this feature would stay on the empty fallback forever.
// A save failure is cosmetic (matches stampVersionIfNeeded): warn and continue.
func recordDisplayVersionIfChanged(instanceDir string, state *config.LocalState, displayVersion string) {
	if state.DisplayVersion == displayVersion {
		return
	}
	state.DisplayVersion = displayVersion
	if err := state.Save(instanceDir); err != nil {
		logging.Infof("  Warning: saving display version failed: %v\n", err)
	}
}

// buildDisplayVersion assembles the pack version string shown in summaries and
// stamped into configs.
func buildDisplayVersion(m *manifest.DailyManifest, db *assets.AssetsDB, mode, configVersion string, opts Options) versionstamp.DisplayVersion {
	count := db.LatestDaily
	if mode == manifest.ModeExperimental {
		count = db.LatestExperimental
	}
	// --latest picks mods past the counted build, marked with a "+" on the count.
	return versionstamp.Build(configVersion, mode, count, m.LastUpdated, opts.Latest)
}

// stampVersionIfNeeded writes the installed pack version into the files DAXXL
// stamps at assembly time. Purely cosmetic, so failures only warn.
func stampVersionIfNeeded(instanceDir, gameDir string, v versionstamp.DisplayVersion, opts Options, result *UpdateResult) {
	if opts.DryRun || opts.NoVersionStamp {
		return
	}
	// ConfigSkipped means snapshotAndUpdateConfigsIfNeeded left state.ConfigVersion
	// at its old value (the .gtnh-configs repo is missing), so the instance never
	// actually moved to configVersion — do not stamp a version it is not on.
	if result.ConfigSkipped {
		return
	}

	stamped, err := versionstamp.Apply(instanceDir, gameDir, v)
	if err != nil {
		logging.Infof("  Warning: version stamping failed: %v\n", err)
	}
	if len(stamped) > 0 {
		logging.Debugf("Verbose: version stamped %v as %q\n", stamped, v.Long)
	}
	result.StampedFiles = stamped
}
