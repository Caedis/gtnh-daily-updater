// Package modapply applies mod changes to an instance: it replaces the mod jars
// and keeps the lwjgl3ify launcher library in step with them.
package modapply

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/caedis/gtnh-daily-updater/internal/config"
	"github.com/caedis/gtnh-daily-updater/internal/diff"
	"github.com/caedis/gtnh-daily-updater/internal/downloader"
	"github.com/caedis/gtnh-daily-updater/internal/fileutil"
	"github.com/caedis/gtnh-daily-updater/internal/logging"
	"github.com/caedis/gtnh-daily-updater/internal/lwjgl3ify"
)

// stagingDir holds new files before the swap and replaced files during it. It
// is outside mods/ so scans never see it.
const stagingDir = ".gtnh-mods-tmp"

// Request describes the mod changes to apply.
type Request struct {
	InstanceDir string
	GameDir     string
	Side        string
	Changes     []diff.ModChange
	// Downloads has an entry for every added or updated mod, by mod name.
	Downloads map[string]downloader.Download
	Installed map[string]config.InstalledMod
	// LibraryVersion is the recorded launcher library version, empty if unknown.
	LibraryVersion string

	Concurrency int
	GithubToken string
	CacheDir    string // empty disables caching
	OnProgress  func(downloader.Progress)
}

// Result is what is installed after the changes.
type Result struct {
	Mods           map[string]config.InstalledMod
	LibraryVersion string
}

// Apply installs the changes. Everything is downloaded before any installed
// file is touched, and on error the previous jars are put back.
func Apply(ctx context.Context, req Request) (Result, error) {
	staging := filepath.Join(req.GameDir, stagingDir)
	// A killed run leaves its staging directory behind.
	if err := os.RemoveAll(staging); err != nil {
		return Result{}, fmt.Errorf("clearing %s: %w", stagingDir, err)
	}
	s := &swap{
		modsDir: filepath.Join(req.GameDir, "mods"),
		newDir:  filepath.Join(staging, "new"),
		oldDir:  filepath.Join(staging, "old"),
		placed:  make(map[string]bool),
	}
	for _, dir := range []string{s.modsDir, s.newDir, s.oldDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return Result{}, fmt.Errorf("creating directory: %w", err)
		}
	}
	keepStaging := false
	defer func() {
		if !keepStaging {
			_ = os.RemoveAll(staging)
		}
	}()

	libraryVersion, updateLibrary := LibraryUpdate(req.InstanceDir, req.Side, req.LibraryVersion, req.Changes)
	library := lwjgl3ify.LibraryDownload(req.Side, libraryVersion)
	downloads, err := collectDownloads(req)
	if err != nil {
		return Result{}, err
	}
	if updateLibrary {
		logging.Infof("Updating lwjgl3ify launcher library to %s...\n", libraryVersion)
		downloads = append(downloads, library)
	}
	if err := download(ctx, req, downloads, s.newDir); err != nil {
		return Result{}, err
	}

	mods, err := s.swapMods(req)
	if err == nil && updateLibrary {
		err = s.installLibrary(req, library.Filename)
	}
	if err != nil {
		if undoErr := s.undo(); undoErr != nil {
			keepStaging = true
			return Result{}, fmt.Errorf("%w; could not restore all files, they are in %s: %w", err, s.oldDir, undoErr)
		}
		return Result{}, err
	}
	return Result{Mods: mods, LibraryVersion: libraryVersion}, nil
}

// LibraryUpdate returns the launcher library version that matches the mods after
// changes, empty without lwjgl3ify, and whether that version must be installed.
func LibraryUpdate(instanceDir, side, recorded string, changes []diff.ModChange) (version string, needed bool) {
	i := slices.IndexFunc(changes, func(c diff.ModChange) bool {
		return c.Type != diff.Removed && lwjgl3ify.IsMod(c.Name)
	})
	if i < 0 {
		return "", false
	}
	change := changes[i]
	if recorded == "" && change.Type == diff.Unchanged {
		// Instances from before versions were recorded: trust a library that is there.
		return change.NewVersion, !lwjgl3ify.LibraryExists(instanceDir, side)
	}
	return change.NewVersion, recorded != change.NewVersion
}

func collectDownloads(req Request) ([]downloader.Download, error) {
	var downloads []downloader.Download
	for _, c := range req.Changes {
		switch c.Type {
		case diff.Added:
			logging.Infof("  + Adding %s %s\n", c.Name, c.NewVersion)
		case diff.Updated:
			logging.Infof("  ~ Updating %s %s → %s\n", c.Name, c.OldVersion, c.NewVersion)
		default:
			continue
		}
		dl, ok := req.Downloads[c.Name]
		if !ok {
			return nil, fmt.Errorf("no download for %s %s", c.Name, c.NewVersion)
		}
		downloads = append(downloads, dl)
	}
	return downloads, nil
}

func download(ctx context.Context, req Request, downloads []downloader.Download, dest string) error {
	if len(downloads) == 0 {
		return nil
	}
	logging.Infof("Downloading %d file(s)...\n", len(downloads))
	results := downloader.Run(ctx, downloads, dest, req.Concurrency, req.GithubToken, req.CacheDir, req.OnProgress)

	var failed, hashFailed []string
	for _, r := range results {
		if r.Err == nil {
			continue
		}
		failed = append(failed, fmt.Sprintf("%s: %v", r.Download.Filename, r.Err))
		if errors.Is(r.Err, downloader.ErrHashMismatch) {
			hashFailed = append(hashFailed, r.Download.Filename)
		}
	}
	logging.Infof("  [%d/%d] files downloaded\n", len(results)-len(failed), len(results))
	if len(hashFailed) > 0 {
		return fmt.Errorf("hash validation failed after 3 retries for: %s (all download errors: %s)", strings.Join(hashFailed, ", "), strings.Join(failed, "; "))
	}
	if len(failed) > 0 {
		return fmt.Errorf("download failures: %s", strings.Join(failed, "; "))
	}
	return nil
}

// swap moves files between the instance and staging, remembering each move.
type swap struct {
	modsDir, newDir, oldDir string

	moves  []move
	placed map[string]bool // mod filenames installed by this swap
}

type move struct{ from, to string }

// swapMods replaces the jars one mod at a time and returns the installed mods.
func (s *swap) swapMods(req Request) (map[string]config.InstalledMod, error) {
	mods := maps.Clone(req.Installed)
	if mods == nil {
		mods = make(map[string]config.InstalledMod)
	}
	s.fixFilenames(mods)

	for _, c := range req.Changes {
		if c.Type == diff.Unchanged {
			continue
		}
		old := mods[c.Name]
		// Another mod may have just installed a jar under this name.
		if old.Filename != "" && !s.placed[old.Filename] {
			if err := s.setAside(filepath.Join(s.modsDir, old.Filename)); err != nil {
				return nil, fmt.Errorf("removing %s: %w", old.Filename, err)
			}
		}
		if c.Type == diff.Removed {
			delete(mods, c.Name)
			logging.Infof("  - Removed %s %s\n", c.Name, c.OldVersion)
			continue
		}

		raw := req.Downloads[c.Name].Filename
		name := diskName(raw, old.Disabled())
		if !s.placed[name] {
			if err := s.place(fileutil.SanitizeFilename(raw), filepath.Join(s.modsDir, name)); err != nil {
				return nil, fmt.Errorf("installing %s: %w", name, err)
			}
			s.placed[name] = true
		}
		mods[c.Name] = config.InstalledMod{Version: c.NewVersion, Filename: name, RawFilename: raw, Side: c.Side}
	}
	return mods, nil
}

// diskName is the name a jar gets in mods/. Scans rely on the same rules, so a
// different name would be downloaded again on the next run.
func diskName(rawFilename string, disabled bool) string {
	name := fileutil.SanitizeFilename(rawFilename)
	if disabled {
		name += config.DisabledSuffix
	}
	return name
}

// fixFilenames renames jars whose name no longer matches the current
// sanitization rules, so they are not downloaded again as a duplicate. Entries
// without a version are stale jars about to be replaced. Failures are not fatal.
func (s *swap) fixFilenames(mods map[string]config.InstalledMod) {
	for name, installed := range mods {
		if installed.RawFilename == "" || installed.Filename == "" || installed.Version == "" {
			continue
		}
		want := path.Join(path.Dir(installed.Filename), diskName(installed.RawFilename, installed.Disabled()))
		if want == installed.Filename {
			continue
		}
		from, to := filepath.Join(s.modsDir, installed.Filename), filepath.Join(s.modsDir, want)
		if !exists(from) || exists(to) {
			continue
		}
		if err := s.move(from, to); err != nil {
			logging.Debugf("Verbose: filename fix failed mod=%s %s->%s: %v\n", name, installed.Filename, want, err)
			continue
		}
		logging.Debugf("Verbose: fixed filename mod=%s %s->%s\n", name, installed.Filename, want)
		installed.Filename = want
		mods[name] = installed
	}
}

func (s *swap) installLibrary(req Request, filename string) error {
	var err error
	if path := lwjgl3ify.ServerLibraryPath(req.InstanceDir); strings.EqualFold(req.Side, "client") {
		err = lwjgl3ify.InstallClientLibrary(filepath.Join(s.newDir, fileutil.SanitizeFilename(filename)), req.InstanceDir)
	} else {
		err = s.place(fileutil.SanitizeFilename(filename), path)
	}
	if err != nil {
		return fmt.Errorf("updating lwjgl3ify launcher library: %w", err)
	}
	return nil
}

// place installs a downloaded file at dest, setting aside any file already there.
func (s *swap) place(stagedName, dest string) error {
	if err := s.setAside(dest); err != nil {
		return err
	}
	return s.move(filepath.Join(s.newDir, stagedName), dest)
}

// setAside moves path into staging if it exists.
func (s *swap) setAside(path string) error {
	if !exists(path) {
		return nil
	}
	// The number keeps files with the same name apart.
	return s.move(path, filepath.Join(s.oldDir, fmt.Sprintf("%d-%s", len(s.moves), filepath.Base(path))))
}

func (s *swap) move(from, to string) error {
	if err := moveFile(from, to); err != nil {
		return err
	}
	s.moves = append(s.moves, move{from, to})
	return nil
}

// undo reverses every move, newest first.
func (s *swap) undo() error {
	var errs []error
	for _, m := range slices.Backward(s.moves) {
		if err := moveFile(m.to, m.from); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// moveFile renames a file, or copies it when mods/ is on another filesystem.
func moveFile(from, to string) error {
	renameErr := os.Rename(from, to)
	if renameErr == nil {
		return nil
	}
	tmp := to + ".tmp"
	defer os.Remove(tmp)
	if err := fileutil.CopyFile(from, tmp); err != nil {
		return renameErr
	}
	if err := os.Rename(tmp, to); err != nil {
		return err
	}
	if err := os.Remove(from); err != nil {
		_ = os.Remove(to)
		return err
	}
	return nil
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}
