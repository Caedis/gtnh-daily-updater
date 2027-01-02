package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/caedis/gtnh-daily-updater/internal/fileutil"
)

const StateFile = ".gtnh-daily-updater.json"

type LocalState struct {
	Side          string `json:"side"`
	Mode          string `json:"mode,omitempty"`
	ManifestDate  string `json:"manifest_date"`
	ConfigVersion string `json:"config_version"`
	// DisplayVersion is the pack version as shown in game, e.g.
	// "2.9.x (Daily 648) - 2026-07-28". Empty on state files written before
	// this was tracked.
	DisplayVersion      string `json:"display_version,omitempty"`
	TranslationRelease  string `json:"translation_release,omitempty"`
	DefaultGuideRelease string `json:"default_guide_release,omitempty"`
	DefaultGuideSHA256  string `json:"default_guide_sha256,omitempty"`
	// LauncherLibraryVersion is the installed lwjgl3ify launcher library, empty if unknown.
	LauncherLibraryVersion string `json:"launcher_library_version,omitempty"`
	// DefaultQuestsVersion is the config version whose packed quests were installed.
	DefaultQuestsVersion string                  `json:"default_quests_version,omitempty"`
	Mods                 map[string]InstalledMod `json:"mods"`
	ExcludeMods          []string                `json:"exclude_mods,omitempty"`
	ExtraMods            map[string]ExtraModSpec `json:"extra_mods,omitempty"`
}

type ExtraModSpec struct {
	Version string `json:"version,omitempty"`
	Source  string `json:"source,omitempty"`
	Side    string `json:"side,omitempty"`
	Match   string `json:"match,omitempty"`
}

type InstalledMod struct {
	Version string `json:"version"`
	// Filename is the slash-separated path of the jar relative to mods/.
	Filename string `json:"filename"`
	Side     string `json:"side"`
	// RawFilename is the canonical assets-DB filename, before cross-OS
	// sanitization. Filename holds the actual on-disk name (which may be the
	// sanitized form). Persisting both lets the updater migrate an existing jar
	// when the sanitization rules change, instead of treating it as missing and
	// re-downloading a duplicate. Empty for jars with no known canonical name
	// (e.g. user-added or pre-migration state).
	RawFilename string `json:"raw_filename,omitempty"`
}

// DisabledSuffix is appended to mod filenames by Prism/MultiMC to disable a mod
// without deleting it (e.g. "SomeMod-1.2.3.jar.disabled").
const DisabledSuffix = ".disabled"

// Disabled reports whether the mod's jar on disk is disabled.
func (m InstalledMod) Disabled() bool {
	return strings.HasSuffix(m.Filename, ".jar"+DisabledSuffix)
}

// Load reads the local state from the instance directory.
func Load(instanceDir string) (*LocalState, error) {
	path := filepath.Join(instanceDir, StateFile)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("no %s found - run 'init' first", StateFile)
		}
		return nil, fmt.Errorf("reading state: %w", err)
	}

	var state LocalState
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, fmt.Errorf("parsing state: %w", err)
	}

	// Backward-compatibility migration:
	// - old "mode" held side (client/server)
	// - old "manifest_track" held daily/experimental
	var legacy struct {
		ManifestTrack string `json:"manifest_track"`
	}
	_ = json.Unmarshal(data, &legacy)

	if state.Side == "" {
		switch strings.ToLower(state.Mode) {
		case "client", "server":
			state.Side = state.Mode
			state.Mode = ""
		}
	}
	if state.Mode == "" && legacy.ManifestTrack != "" {
		state.Mode = legacy.ManifestTrack
	}

	if state.Mods == nil {
		state.Mods = make(map[string]InstalledMod)
	}

	return &state, nil
}

// GameDir returns the directory containing mods/ and config/.
// On Prism/MultiMC clients, this is <instanceDir>/.minecraft/.
// On servers and other layouts, this is just instanceDir.
func GameDir(instanceDir string) string {
	if abs, err := filepath.Abs(instanceDir); err == nil {
		instanceDir = abs
	}
	dotMC := filepath.Join(instanceDir, ".minecraft")
	if info, err := os.Stat(dotMC); err == nil && info.IsDir() {
		return dotMC
	}
	return instanceDir
}

// Save writes the local state to the instance directory.
func (s *LocalState) Save(instanceDir string) error {
	path := filepath.Join(instanceDir, StateFile)

	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling state: %w", err)
	}

	if err := fileutil.WriteFileAtomic(path, data, 0o644); err != nil {
		return fmt.Errorf("writing state: %w", err)
	}

	return nil
}
