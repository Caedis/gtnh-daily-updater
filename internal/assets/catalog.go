package assets

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"slices"
	"strings"
)

// catalogSchemaVersion is the only catalog format this tool understands.
const catalogSchemaVersion = 2

// parseCatalog reads the catalog and build counters from a gzipped tar of the
// DreamAssemblerXXL repo. It stops once both are complete, because they make up
// only the first few percent of the archive.
func parseCatalog(r io.Reader) (*AssetsDB, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, err
	}
	defer gz.Close()

	db := &AssetsDB{}
	mods := make(map[string]*AssetEntry)
	mod := func(id string) *AssetEntry {
		if mods[id] == nil {
			mods[id] = &AssetEntry{ID: id}
		}
		return mods[id]
	}

	schema := 0
	seenCatalog, seenConfig := false, false
	counters := 0
	for tr := tar.NewReader(gz); ; {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		// Drop the archive's "<repo>-<ref>/" root.
		_, name, _ := strings.Cut(hdr.Name, "/")
		inCatalog := strings.HasPrefix(name, "catalog/")
		if seenCatalog && !inCatalog && counters == 2 {
			break
		}
		seenCatalog = seenCatalog || inCatalog
		if hdr.Typeflag != tar.TypeReg {
			continue
		}

		dir, file := path.Split(name)
		id := strings.TrimSuffix(file, path.Ext(file))
		dec := json.NewDecoder(tr)
		switch {
		case name == "catalog/format.json":
			var format struct {
				SchemaVersion int `json:"schema_version"`
			}
			err = dec.Decode(&format)
			schema = format.SchemaVersion
		case name == "catalog/config.json":
			err = dec.Decode(&db.Config)
			seenConfig = true
		case name == "catalog/translations.json":
			err = dec.Decode(&db.Translations)
		case name == "automated-builds-metadata/daily.json":
			db.LatestDaily, err = decodeCounter(dec)
			counters++
		case name == "automated-builds-metadata/experimental.json":
			db.LatestExperimental, err = decodeCounter(dec)
			counters++
		case dir == "catalog/mods/":
			err = decodeModMetadata(dec, mod(id))
		case dir == "catalog/state/":
			err = dec.Decode(mod(id)) // latest_version
		case dir == "catalog/versions/":
			mod(id).Versions, err = decodeVersions(dec)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}

	if schema != catalogSchemaVersion {
		return nil, fmt.Errorf("unsupported catalog format (schema %d, want %d): gtnh-daily-updater may need an update", schema, catalogSchemaVersion)
	}
	if !seenConfig {
		return nil, errors.New("catalog/config.json missing from archive")
	}
	for _, id := range slices.Sorted(maps.Keys(mods)) {
		if mods[id].Name == "" {
			return nil, fmt.Errorf("catalog mod %q has no name", id)
		}
		db.Mods = append(db.Mods, *mods[id])
	}
	db.BuildIndex()
	return db, nil
}

func decodeCounter(dec *json.Decoder) (int, error) {
	var counter struct {
		Latest int `json:"latest"`
	}
	err := dec.Decode(&counter)
	return counter.Latest, err
}

func decodeModMetadata(dec *json.Decoder, entry *AssetEntry) error {
	meta := struct {
		*AssetEntry
		LegacySection string    `json:"legacy_section"`
		AutoUpdate    *struct{} `json:"auto_update"`
	}{AssetEntry: entry}
	if err := dec.Decode(&meta); err != nil {
		return err
	}
	// Same rule as DreamAssemblerXXL's GTNHModInfo.is_github.
	if meta.LegacySection == "external_mods" || meta.LegacySection == "" && meta.AutoUpdate == nil {
		entry.Source = "external"
	}
	return nil
}

// decodeVersions reads a JSONL version history.
func decodeVersions(dec *json.Decoder) ([]VersionAsset, error) {
	var versions []VersionAsset
	for {
		var row struct {
			VersionAsset
			Origin struct {
				Repo               string `json:"repo"`
				ProjectID          int    `json:"project_id"`
				DownloadURL        string `json:"download_url"`
				BrowserDownloadURL string `json:"browser_download_url"`
			} `json:"origin"`
		}
		if err := dec.Decode(&row); errors.Is(err, io.EOF) {
			return versions, nil
		} else if err != nil {
			return nil, err
		}
		row.VersionAsset.DownloadURL = row.Origin.DownloadURL
		row.VersionAsset.BrowserDownloadURL = row.Origin.BrowserDownloadURL
		// Keyed on repo/project, not origin.type, which is null on some rows.
		if row.Origin.Repo != "" {
			row.VersionAsset.Source = githubSourcePrefix + strings.ToLower(row.Origin.Repo)
		} else if row.Origin.ProjectID != 0 {
			row.VersionAsset.Source = fmt.Sprintf("curseforge:%d", row.Origin.ProjectID)
		}
		versions = append(versions, row.VersionAsset)
	}
}
