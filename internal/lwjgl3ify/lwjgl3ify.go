package lwjgl3ify

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/caedis/gtnh-daily-updater/internal/downloader"
)

const (
	releaseURL    = "https://github.com/GTNewHorizons/lwjgl3ify/releases/download"
	patchesPrefix = "lwjgl3ify-"
	patchesSuffix = "-forgePatches.jar"
)

// IsMod reports whether name is the lwjgl3ify mod.
func IsMod(name string) bool {
	return strings.EqualFold(name, "lwjgl3ify")
}

// LibraryDownload returns the launcher library download for side: a MultiMC zip
// on clients, the forgePatches jar on servers.
func LibraryDownload(side, version string) downloader.Download {
	name := patchesPrefix + version + patchesSuffix
	if strings.EqualFold(side, "client") {
		name = patchesPrefix + version + "-multimc.zip"
	}
	return downloader.Download{
		URL:      releaseURL + "/" + version + "/" + name,
		Filename: name,
		// Cached apart from the mod jars, which have their own eviction limit.
		ModName: "lwjgl3ify-launcher",
	}
}

// ServerLibraryPath is where servers keep the forgePatches jar.
func ServerLibraryPath(instanceDir string) string {
	return filepath.Join(instanceDir, "lwjgl3ify-forgePatches.jar")
}

// LibraryExists reports whether a launcher library of any version is installed.
func LibraryExists(instanceDir, side string) bool {
	if !strings.EqualFold(side, "client") {
		_, err := os.Stat(ServerLibraryPath(instanceDir))
		return err == nil
	}
	entries, _ := os.ReadDir(filepath.Join(instanceDir, "libraries"))
	return slices.ContainsFunc(entries, func(e os.DirEntry) bool {
		return !e.IsDir() && isForgePatches(e.Name())
	})
}

func isForgePatches(name string) bool {
	return strings.HasPrefix(name, patchesPrefix) && strings.HasSuffix(name, patchesSuffix)
}

// InstallClientLibrary applies a downloaded MultiMC zip to a client instance.
// This replaces:
//   - libraries/lwjgl3ify-*-forgePatches.jar
//   - patches/*.json
//   - mmc-pack.json
func InstallClientLibrary(zipPath, instanceDir string) error {
	// A zip that does not open must not cost the installed library.
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("opening lwjgl3ify multimc zip: %w", err)
	}
	r.Close()

	if err := removeOldForgePatches(filepath.Join(instanceDir, "libraries")); err != nil {
		return fmt.Errorf("removing old forgePatches: %w", err)
	}
	if err := extractMultimcZip(zipPath, instanceDir); err != nil {
		return fmt.Errorf("extracting lwjgl3ify multimc zip: %w", err)
	}
	return nil
}

// removeOldForgePatches deletes any existing lwjgl3ify-*-forgePatches.jar from the given directory.
func removeOldForgePatches(dir string) error {
	return filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if path == dir {
			return nil
		}
		if d.IsDir() {
			return filepath.SkipDir
		}
		name := d.Name()
		if isForgePatches(name) {
			if err := os.Remove(path); err != nil {
				return fmt.Errorf("removing %s: %w", name, err)
			}
		}
		return nil
	})
}

// extractMultimcZip extracts the multimc zip into the instance directory.
// It only extracts: libraries/, patches/, and mmc-pack.json.
func extractMultimcZip(zipPath, instanceDir string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()

	allowedPrefixes := []string{"libraries/", "patches/", "mmc-pack.json"}

	for _, f := range r.File {
		name := f.Name

		// Only extract known safe paths
		allowed := false
		for _, prefix := range allowedPrefixes {
			if name == prefix || strings.HasPrefix(name, prefix) {
				allowed = true
				break
			}
		}
		if !allowed {
			continue
		}

		destPath := filepath.Join(instanceDir, name)

		// Security check: prevent path traversal
		absDest, err := filepath.Abs(instanceDir)
		if err != nil {
			return err
		}
		absPath, err := filepath.Abs(destPath)
		if err != nil {
			return err
		}
		if absPath != absDest && !strings.HasPrefix(absPath, absDest+string(os.PathSeparator)) {
			continue
		}

		if f.FileInfo().IsDir() {
			os.MkdirAll(destPath, 0755)
			continue
		}

		if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
			return err
		}

		rc, err := f.Open()
		if err != nil {
			return err
		}

		outFile, err := os.Create(destPath)
		if err != nil {
			rc.Close()
			return err
		}

		_, err = io.Copy(outFile, rc)
		rc.Close()
		outFile.Close()
		if err != nil {
			return err
		}
	}

	return nil
}
