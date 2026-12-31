package manifest

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const (
	DailyManifestURL        = "https://raw.githubusercontent.com/GTNewHorizons/DreamAssemblerXXL/master/releases/manifests/daily.json"
	ExperimentalManifestURL = "https://raw.githubusercontent.com/GTNewHorizons/DreamAssemblerXXL/master/releases/manifests/experimental.json"

	ModeDaily        = "daily"
	ModeExperimental = "experimental"
)

// schemaVersion is the only manifest format this tool understands.
const schemaVersion = 2

type DailyManifest struct {
	SchemaVersion int    `json:"schema_version"`
	Version       string `json:"version"`
	LastVersion   string `json:"last_version"`
	LastUpdated   string `json:"last_updated"`
	Config        string `json:"config"`
	// Mods is keyed by catalog ID as fetched, and by mod name after ResolveNames.
	Mods map[string]ModInfo `json:"mods"`
}

type ModInfo struct {
	Version string `json:"version_tag"`
	Side    string `json:"side"`
}

// ResolveNames rekeys Mods from catalog IDs to mod names, which is what state
// files, excludes and extras use. Call it once per fetched manifest.
func (m *DailyManifest) ResolveNames(nameForID func(id string) (string, bool)) error {
	named := make(map[string]ModInfo, len(m.Mods))
	for id, info := range m.Mods {
		name, ok := nameForID(id)
		if !ok {
			return fmt.Errorf("manifest mod %q not found in assets DB", id)
		}
		named[name] = info
	}
	m.Mods = named
	return nil
}

// ParseMode validates and normalizes a manifest mode.
// Empty values default to "daily".
func ParseMode(mode string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", ModeDaily:
		return ModeDaily, nil
	case ModeExperimental:
		return ModeExperimental, nil
	default:
		return "", fmt.Errorf("mode must be %q or %q", ModeDaily, ModeExperimental)
	}
}

// URLForMode returns the manifest URL for a normalized mode.
func URLForMode(mode string) (string, error) {
	normalized, err := ParseMode(mode)
	if err != nil {
		return "", err
	}

	switch normalized {
	case ModeExperimental:
		return ExperimentalManifestURL, nil
	default:
		return DailyManifestURL, nil
	}
}

// Fetch downloads and parses the selected manifest from GitHub.
func Fetch(ctx context.Context, mode string) (*DailyManifest, error) {
	manifestURL, err := URLForMode(mode)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, manifestURL, nil)
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching manifest: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetching manifest: HTTP %d", resp.StatusCode)
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading manifest: %w", err)
	}

	var m DailyManifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parsing manifest: %w", err)
	}
	// An unknown format could parse as an empty mod list and remove every mod.
	if m.SchemaVersion != schemaVersion || m.Mods == nil {
		return nil, fmt.Errorf("unsupported manifest format (schema %d, want %d): gtnh-daily-updater may need an update", m.SchemaVersion, schemaVersion)
	}

	return &m, nil
}
