package updater

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/caedis/gtnh-daily-updater/internal/assets"
	"github.com/caedis/gtnh-daily-updater/internal/config"
	"github.com/caedis/gtnh-daily-updater/internal/diff"
	"github.com/caedis/gtnh-daily-updater/internal/downloader"
	"github.com/caedis/gtnh-daily-updater/internal/fileutil"
	"github.com/caedis/gtnh-daily-updater/internal/gitconfigs"
	"github.com/caedis/gtnh-daily-updater/internal/logging"
	"github.com/caedis/gtnh-daily-updater/internal/lwjgl3ify"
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

	filenameIdx := db.BuildFilenameIndex()
	// Do not apply excludes during refresh. Excluded manifest mods still need to
	// be detected on disk so diff can mark them as Removed and delete their jars.
	scannedMods, err := scanInstalledMods(modsDir, filenameIdx, allManifestMods, nil, state.Side)
	if err != nil {
		return fmt.Errorf("scanning mods directory: %w", err)
	}

	// Preserve previously tracked mods when their recorded jar still exists on
	// disk but scan couldn't identify them. This covers versions fetched via
	// --latest that are newer than the assets DB index.
	diskFiles, err := listTopLevelJarFiles(modsDir)
	if err != nil {
		return fmt.Errorf("scanning mods directory: %w", err)
	}

	// Don't preserve an old mod identity if its jar was already claimed by
	// another identity during the scan, e.g. after a manifest mod rename.
	claimedFiles := make(map[string]bool, len(scannedMods))
	for _, installed := range scannedMods {
		if installed.Filename != "" {
			claimedFiles[installed.Filename] = true
		}
	}

	for _, modName := range slices.Sorted(maps.Keys(state.Mods)) {
		installed := state.Mods[modName]
		if _, already := scannedMods[modName]; already {
			continue
		}
		if installed.Filename == "" || !diskFiles[installed.Filename] {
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
	// unclaimed disk jars so removeOutdatedJars can delete them later.
	maps.Copy(scannedMods, detectStaleJars(allManifestMods, scannedMods, diskFiles, db))

	state.Mods = scannedMods
	logging.Debugf("Verbose: scanned installed mods=%d\n", len(scannedMods))
	return nil
}

// reconcileSanitizedFilenames renames on-disk jars whose recorded on-disk name
// no longer matches the current sanitization of their canonical (RawFilename)
// name, updating the in-memory entry to the new name. Stale entries (Version
// == "") are skipped — they are placeholders slated for removal/replacement,
// not for renaming. Renames that would clobber an existing file are skipped.
func reconcileSanitizedFilenames(mods map[string]config.InstalledMod, modsDir string) {
	for name, installed := range mods {
		if installed.RawFilename == "" || installed.Filename == "" || installed.Version == "" {
			continue
		}
		want := fileutil.SanitizeFilename(installed.RawFilename)
		if isDisabledFilename(installed.Filename) {
			want += disabledSuffix
		}
		if want == installed.Filename {
			continue
		}
		oldPath := filepath.Join(modsDir, installed.Filename)
		newPath := filepath.Join(modsDir, want)
		if _, err := os.Stat(oldPath); err != nil {
			continue // nothing on disk to rename
		}
		if _, err := os.Stat(newPath); err == nil {
			continue // destination exists; don't clobber
		}
		if err := os.Rename(oldPath, newPath); err != nil {
			logging.Debugf("Verbose: filename reconcile failed mod=%s %s->%s: %v\n", name, installed.Filename, want, err)
			continue
		}
		logging.Debugf("Verbose: reconciled filename mod=%s %s->%s\n", name, installed.Filename, want)
		installed.Filename = want
		mods[name] = installed
	}
}

func resolveConfiguredExtras(ctx context.Context, state *config.LocalState, db *assets.AssetsDB, opts Options) (map[string]diff.ResolvedExtraMod, map[string]resolvedExtra, error) {
	resolvedExtras := make(map[string]diff.ResolvedExtraMod)
	extraDownloads := make(map[string]resolvedExtra)

	if len(state.ExtraMods) == 0 {
		return resolvedExtras, extraDownloads, nil
	}

	logging.Infof("Resolving %d extra mod(s)...\n", len(state.ExtraMods))
	var unresolvedExtras []string
	for _, name := range slices.Sorted(maps.Keys(state.ExtraMods)) {
		spec := state.ExtraMods[name]
		logging.Debugf("Verbose: resolving extra mod %s source=%q version=%q side=%q\n", name, spec.Source, spec.Version, spec.Side)
		resolved, dlInfo, err := resolveExtraMod(ctx, name, spec, db, opts.GithubToken, opts.CurseForgeKey, opts.Latest)
		if err != nil {
			unresolvedExtras = append(unresolvedExtras, fmt.Sprintf("%s (%v)", name, err))
			logging.Debugf("Verbose: failed resolving extra mod %s: %v\n", name, err)
			continue
		}
		resolvedExtras[name] = resolved
		extraDownloads[name] = dlInfo
		logging.Debugf("Verbose: resolved extra mod %s version=%s filename=%s github-api=%t\n", name, resolved.Version, dlInfo.Filename, dlInfo.IsGitHubAPI)
	}
	if len(unresolvedExtras) > 0 {
		return nil, nil, fmt.Errorf("failed to resolve extra mods: %s", strings.Join(unresolvedExtras, "; "))
	}

	return resolvedExtras, extraDownloads, nil
}

func selectDownloadChanges(changes []diff.ModChange) []diff.ModChange {
	var needsDownload []diff.ModChange
	for _, c := range changes {
		if c.Type == diff.Added || c.Type == diff.Updated {
			needsDownload = append(needsDownload, c)
		}
	}
	return needsDownload
}

func resolveDownloadsForChanges(ctx context.Context, needsDownload []diff.ModChange, db *assets.AssetsDB, opts Options, extraDownloads, latestDownloads map[string]resolvedExtra, installedMods map[string]config.InstalledMod) ([]downloader.Download, error) {
	var downloads []downloader.Download
	var unresolved []string

	for _, c := range needsDownload {
		dl, ok := resolveModDownload(ctx, db, c.Name, c.NewVersion, opts.GithubToken, extraDownloads, latestDownloads)
		if !ok {
			unresolved = append(unresolved, c.Name)
			continue
		}
		// Preserve a manually disabled mod's `.disabled` suffix across updates.
		if isDisabledFilename(installedMods[c.Name].Filename) {
			dl.Disabled = true
		}
		downloads = append(downloads, dl)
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

func ensureModsDir(modsDir string, rollback func(error) error) error {
	if err := os.MkdirAll(modsDir, 0o755); err != nil {
		return rollback(fmt.Errorf("creating mods directory: %w", err))
	}
	return nil
}

func removeOutdatedJars(changes []diff.ModChange, installedMods map[string]config.InstalledMod, modsDir string, rollback func(error) error) error {
	for _, c := range changes {
		switch c.Type {
		case diff.Removed:
			if installed, ok := installedMods[c.Name]; ok && installed.Filename != "" {
				jarPath := filepath.Join(modsDir, installed.Filename)
				if err := os.Remove(jarPath); err != nil && !os.IsNotExist(err) {
					return rollback(fmt.Errorf("removing %s: %w", installed.Filename, err))
				}
				logging.Infof("  - Removed %s %s\n", c.Name, c.OldVersion)
			}
		case diff.Updated:
			if installed, ok := installedMods[c.Name]; ok && installed.Filename != "" {
				jarPath := filepath.Join(modsDir, installed.Filename)
				if err := os.Remove(jarPath); err != nil && !os.IsNotExist(err) {
					return rollback(fmt.Errorf("removing %s: %w", installed.Filename, err))
				}
			}
		}
	}
	return nil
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

func downloadMods(ctx context.Context, downloads []downloader.Download, needsDownload []diff.ModChange, modsDir string, opts Options, cacheDir string, rollback func(error) error) error {
	if len(downloads) == 0 {
		return nil
	}

	for _, c := range needsDownload {
		switch c.Type {
		case diff.Added:
			logging.Infof("  + Adding %s %s\n", c.Name, c.NewVersion)
		case diff.Updated:
			logging.Infof("  ~ Updating %s %s → %s\n", c.Name, c.OldVersion, c.NewVersion)
		}
	}

	logging.Infof("Downloading %d mods...\n", len(downloads))
	results := downloader.Run(ctx, downloads, modsDir, opts.Concurrency, opts.GithubToken, cacheDir, func(p downloader.Progress) {
		logging.Infof("\r  [%d/%d] mods downloaded", p.Completed, p.Total)
	})
	logging.Infoln()

	var failed []string
	var hashFailed []string
	for _, r := range results {
		if r.Err != nil {
			failed = append(failed, fmt.Sprintf("%s: %v", r.Download.Filename, r.Err))
			if errors.Is(r.Err, downloader.ErrHashMismatch) {
				hashFailed = append(hashFailed, r.Download.Filename)
			}
		}
	}
	if len(hashFailed) > 0 {
		return rollback(fmt.Errorf("hash validation failed after 3 retries for: %s (all download errors: %s)", strings.Join(hashFailed, ", "), strings.Join(failed, "; ")))
	}
	if len(failed) > 0 {
		return rollback(fmt.Errorf("download failures: %s", strings.Join(failed, "; ")))
	}

	return nil
}

func updateLwjgl3ifyIfNeeded(ctx context.Context, changes []diff.ModChange, side string, opts Options, rollback func(error) error) error {
	for _, c := range changes {
		if (c.Type == diff.Added || c.Type == diff.Updated) && lwjgl3ify.NeedsUpdate(c.Name) {
			logging.Infof("Updating lwjgl3ify launcher library to %s...\n", c.NewVersion)
			var err error
			if side == "client" {
				err = lwjgl3ify.UpdateClient(ctx, opts.InstanceDir, c.NewVersion, opts.GithubToken)
			} else {
				err = lwjgl3ify.UpdateServer(ctx, opts.InstanceDir, c.NewVersion, opts.GithubToken)
			}
			if err != nil {
				return rollback(fmt.Errorf("updating lwjgl3ify launcher library: %w", err))
			}
			break
		}
	}
	return nil
}

func snapshotAndUpdateConfigsIfNeeded(ctx context.Context, state *config.LocalState, gameDir string, result *UpdateResult, rollback func(error) error, configVersion string) error {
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

	// Always snapshot to capture player changes since last run
	if err := gitconfigs.Snapshot(ctx, gameDir, state.Side, state.ConfigVersion); err != nil {
		return rollback(fmt.Errorf("snapshotting configs: %w", err))
	}

	// Only apply pack update if config version changed
	if state.ConfigVersion == configVersion {
		return nil
	}

	logging.Infoln("Updating configs...")
	// state.ConfigVersion is still the previously applied version here (it is
	// advanced to configVersion later, in persistUpdatedState).
	if err := gitconfigs.ApplyUpdate(ctx, gameDir, state.Side, state.ConfigVersion, configVersion); err != nil {
		return rollback(fmt.Errorf("applying config update: %w", err))
	}
	result.ConfigUpdated = true
	return nil
}

func persistUpdatedState(ctx context.Context, state *config.LocalState, changes []diff.ModChange, m *manifest.DailyManifest, mode string, opts Options, db *assets.AssetsDB, extraDownloads, latestDownloads map[string]resolvedExtra, rollback func(error) error, configVersion, displayVersion string, result *UpdateResult) error {
	for _, c := range changes {
		switch c.Type {
		case diff.Added, diff.Updated:
			// Capture disabled state before the entry is overwritten below.
			wasDisabled := isDisabledFilename(state.Mods[c.Name].Filename)
			filename := ""
			rawFilename := ""
			if dl, ok := resolveModDownload(ctx, db, c.Name, c.NewVersion, opts.GithubToken, extraDownloads, latestDownloads); ok {
				// Record both names: RawFilename is the canonical assets-DB name,
				// Filename is the sanitized form actually written to disk by the
				// downloader. They must agree or the next scan re-downloads.
				rawFilename = dl.Filename
				filename = fileutil.SanitizeFilename(dl.Filename)
				if wasDisabled {
					filename += disabledSuffix
				}
			}
			state.Mods[c.Name] = config.InstalledMod{
				Version:     c.NewVersion,
				Filename:    filename,
				RawFilename: rawFilename,
				Side:        c.Side,
			}
		case diff.Removed:
			delete(state.Mods, c.Name)
		}
	}
	logging.Debugf("Verbose: updated in-memory state mods=%d\n", len(state.Mods))

	if !result.ConfigSkipped {
		state.ConfigVersion = configVersion
		state.DisplayVersion = displayVersion
	}
	state.ManifestDate = m.LastUpdated
	state.Mode = mode

	if err := state.Save(opts.InstanceDir); err != nil {
		return rollback(fmt.Errorf("saving state: %w", err))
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
