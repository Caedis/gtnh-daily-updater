package assets

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"strings"
	"testing"
)

func catalogArchive(t *testing.T, files [][2]string) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range files {
		if err := tw.WriteHeader(&tar.Header{Name: "repo-master/" + f[0], Typeflag: tar.TypeReg, Size: int64(len(f[1]))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(f[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf
}

func TestParseCatalog(t *testing.T) {
	db, err := parseCatalog(catalogArchive(t, [][2]string{
		{"automated-builds-metadata/daily.json", `{"latest": 927, "latest_successful": 926}`},
		{"automated-builds-metadata/experimental.json", `{"latest": 144}`},
		{"catalog/config.json", `{"versions": [{"version_tag": "2.9.0"}, {"version_tag": "2.10.0"}]}`},
		{"catalog/format.json", `{"schema_version": 2}`},
		{"catalog/mods/angelica.json", `{"name": "Angelica", "side": "CLIENT", "legacy_section": "github_mods", "auto_update": {"type": "github"}}`},
		{"catalog/mods/bibliocraft.json", `{"name": "BiblioCraft", "legacy_section": "external_mods", "auto_update": null}`},
		{"catalog/state/angelica.json", `{"latest_version": "2.2.62"}`},
		{"catalog/state/bibliocraft.json", `{"latest_version": "1.11.7"}`},
		{"catalog/translations.json", `{"versions": [{"version_tag": "de_DE-latest", "filename": "de.zip"}]}`},
		{"catalog/versions/angelica.jsonl", `{"version_tag":"2.2.61","filename":"a61.jar","sha256":"abc123","origin":{"download_url":"https://api.github.com/x","browser_download_url":"https://github.com/x"}}
{"version_tag":"2.2.62","filename":"a62.jar","prerelease":true,"sha256":null,"origin":null}
`},
		{"catalog/versions/bibliocraft.jsonl", `{"version_tag":"1.11.7","filename":"b.jar","origin":{"download_url":"https://cdn/b.jar"}}`},
		// Unreadable on purpose: parsing must have stopped by here.
		{"client_assets/x", ""},
		{"catalog/mods/broken.json", `{`},
	}))
	if err != nil {
		t.Fatalf("parseCatalog: %v", err)
	}
	if db.LatestDaily != 927 || db.LatestExperimental != 144 {
		t.Errorf("counters = %d, %d", db.LatestDaily, db.LatestExperimental)
	}
	if got := db.LatestAnyConfigVersion(); got != "2.10.0" {
		t.Errorf("latest config = %q", got)
	}
	if len(db.Translations.Versions) != 1 {
		t.Errorf("translations = %+v", db.Translations)
	}
	if name, ok := db.NameForID("angelica"); !ok || name != "Angelica" {
		t.Errorf("NameForID = %q, %t", name, ok)
	}
	if !db.IsGTNH("Angelica") || db.IsGTNH("BiblioCraft") {
		t.Error("wrong GTNH/external classification")
	}
	if v, err := db.LatestVersion("Angelica"); err != nil || v != "2.2.62" {
		t.Errorf("LatestVersion = %q, %v", v, err)
	}
	if a, b := db.SHA256("Angelica", "2.2.61"), db.SHA256("Angelica", "2.2.62"); a != "abc123" || b != "" {
		t.Errorf("SHA256 = %q, %q", a, b)
	}
	url, file, isAPI, err := db.ResolveDownload("Angelica", "2.2.61")
	if err != nil || url != "https://github.com/x" || file != "a61.jar" || !isAPI {
		t.Errorf("ResolveDownload = %q, %q, %t, %v", url, file, isAPI, err)
	}
}

func TestParseCatalogRejectsUnknownSchema(t *testing.T) {
	_, err := parseCatalog(catalogArchive(t, [][2]string{
		{"catalog/config.json", `{}`},
		{"catalog/format.json", `{"schema_version": 3}`},
	}))
	if err == nil {
		t.Fatal("expected an error for an unknown catalog schema")
	}
}

func TestDecodeVersionsSource(t *testing.T) {
	versions, err := decodeVersions(json.NewDecoder(strings.NewReader(
		`{"version_tag":"1","origin":{"type":"github","repo":"GTNewHorizons/PlanNH"}}
{"version_tag":"2","origin":{"type":null,"repo":"GTNewHorizons/PlanNH"}}
{"version_tag":"3","origin":{"type":"curseforge","project_id":1162488}}
{"version_tag":"4","origin":{"type":"external"}}
{"version_tag":"5","origin":null}`)))
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"github:gtnewhorizons/plannh", "github:gtnewhorizons/plannh", "curseforge:1162488", "", ""} {
		if versions[i].Source != want {
			t.Errorf("version %s source = %q, want %q", versions[i].VersionTag, versions[i].Source, want)
		}
	}
}
