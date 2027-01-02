package updater

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/caedis/gtnh-daily-updater/internal/config"
)

// applyFixture serves a pack that updates mod from 1.0.0 to 2.0.0. Paths
// containing failOn return 404.
func applyFixture(t *testing.T, mod string, failOn *string) string {
	t.Helper()
	instanceDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(instanceDir, "mods"), 0o755); err != nil {
		t.Fatal(err)
	}
	state := &config.LocalState{Side: "server", ConfigVersion: "cfg-1"}
	if err := state.Save(instanceDir); err != nil {
		t.Fatal(err)
	}
	version := func(v string) any {
		name := mod + "-" + v + ".jar"
		url := "https://example.test/" + name
		return map[string]any{"version_tag": v, "filename": name, "download_url": url, "browser_download_url": url}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch p := r.URL.Path; {
		case strings.HasSuffix(p, "/manifests/daily.json"):
			writeJSON(t, w, map[string]any{
				"version": "daily", "last_updated": "2026-02-20", "config": "cfg-1", "schema_version": 2,
				"mods": map[string]any{strings.ToLower(mod): map[string]any{"version_tag": "2.0.0", "side": "BOTH"}},
			})
		case strings.HasSuffix(p, "/heads/master"):
			writeCatalog(t, w, map[string]any{
				"config": map[string]any{"versions": []any{}},
				"mods": []any{map[string]any{
					"name": mod, "latest_version": "2.0.0", "source": "https://example.test/mod", "side": "BOTH",
					"versions": []any{version("2.0.0"), version("1.0.0")},
				}},
			})
		case *failOn != "" && strings.Contains(p, *failOn), !strings.HasSuffix(p, ".jar"):
			w.WriteHeader(http.StatusNotFound)
		default:
			_, _ = w.Write([]byte("new"))
		}
	}))
	t.Cleanup(server.Close)
	t.Cleanup(rewriteDefaultHTTPClient(t, server))
	return instanceDir
}

func writeTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func wantFile(t *testing.T, path, want string) {
	t.Helper()
	if got, err := os.ReadFile(path); err != nil || string(got) != want {
		t.Errorf("%s = %q, %v; want %q", filepath.Base(path), got, err, want)
	}
}

// runFailing expects Run to fail. The deadline cuts the download retry waits short.
func runFailing(t *testing.T, instanceDir string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if _, err := Run(ctx, Options{InstanceDir: instanceDir, NoCache: true}); err == nil {
		t.Fatal("Run succeeded, want a download error")
	}
}

func TestRun_FailedDownloadKeepsDisabledMod(t *testing.T) {
	failOn := "TestMod-2.0.0"
	instanceDir := applyFixture(t, "TestMod", &failOn)
	mods := filepath.Join(instanceDir, "mods")
	writeTestFile(t, filepath.Join(mods, "TestMod-1.0.0.jar.disabled"), "old")

	runFailing(t, instanceDir)
	wantFile(t, filepath.Join(mods, "TestMod-1.0.0.jar.disabled"), "old")

	failOn = ""
	if _, err := Run(t.Context(), Options{InstanceDir: instanceDir, NoCache: true}); err != nil {
		t.Fatal(err)
	}
	wantFile(t, filepath.Join(mods, "TestMod-2.0.0.jar.disabled"), "new")
}

func TestRun_RetriesFailedLauncherLibrary(t *testing.T) {
	failOn := "forgePatches"
	instanceDir := applyFixture(t, "lwjgl3ify", &failOn)
	oldJar := filepath.Join(instanceDir, "mods", "lwjgl3ify-1.0.0.jar")
	library := filepath.Join(instanceDir, "lwjgl3ify-forgePatches.jar")
	writeTestFile(t, oldJar, "old")
	writeTestFile(t, library, "old")

	runFailing(t, instanceDir)
	wantFile(t, oldJar, "old")
	wantFile(t, library, "old")

	failOn = ""
	if _, err := Run(t.Context(), Options{InstanceDir: instanceDir, NoCache: true}); err != nil {
		t.Fatal(err)
	}
	wantFile(t, library, "new")
}

func TestRun_RepairsMissingLauncherLibrary(t *testing.T) {
	failOn := ""
	instanceDir := applyFixture(t, "lwjgl3ify", &failOn)
	writeTestFile(t, filepath.Join(instanceDir, "mods", "lwjgl3ify-2.0.0.jar"), "current")
	library := filepath.Join(instanceDir, "lwjgl3ify-forgePatches.jar")

	if _, err := Run(t.Context(), Options{InstanceDir: instanceDir, NoCache: true, DryRun: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(library); !os.IsNotExist(err) {
		t.Fatalf("dry run installed the library: %v", err)
	}

	result, err := Run(t.Context(), Options{InstanceDir: instanceDir, NoCache: true})
	if err != nil {
		t.Fatal(err)
	}
	if result.UpToDate {
		t.Error("UpToDate = true, want the library repaired")
	}
	wantFile(t, library, "new")

	// The second run has nothing left to repair.
	if result, err = Run(t.Context(), Options{InstanceDir: instanceDir, NoCache: true}); err != nil || !result.UpToDate {
		t.Errorf("second run = %+v, %v; want up to date", result, err)
	}
}

func TestRun_RecordsExistingLauncherLibrary(t *testing.T) {
	failOn := "forgePatches"
	instanceDir := applyFixture(t, "lwjgl3ify", &failOn)
	writeTestFile(t, filepath.Join(instanceDir, "mods", "lwjgl3ify-2.0.0.jar"), "current")
	writeTestFile(t, filepath.Join(instanceDir, "lwjgl3ify-forgePatches.jar"), "current")

	if _, err := Run(t.Context(), Options{InstanceDir: instanceDir, NoCache: true}); err != nil {
		t.Fatal(err)
	}
	state, err := config.Load(instanceDir)
	if err != nil {
		t.Fatal(err)
	}
	if state.LauncherLibraryVersion != "2.0.0" {
		t.Errorf("LauncherLibraryVersion = %q, want 2.0.0", state.LauncherLibraryVersion)
	}
}

func TestRun_SavesModsWhenConfigUpdateFails(t *testing.T) {
	failOn := ""
	instanceDir := applyFixture(t, "TestMod", &failOn)
	writeTestFile(t, filepath.Join(instanceDir, "mods", "TestMod-1.0.0.jar"), "old")
	// Not a git repository, so the config snapshot fails.
	if err := os.Mkdir(filepath.Join(instanceDir, ".gtnh-configs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(t.Context(), Options{InstanceDir: instanceDir, NoCache: true}); err == nil {
		t.Fatal("Run succeeded, want a config error")
	}
	state, err := config.Load(instanceDir)
	if err != nil {
		t.Fatal(err)
	}
	if got := state.Mods["TestMod"].Version; got != "2.0.0" {
		t.Errorf("saved version = %q, want 2.0.0", got)
	}
	if state.ManifestDate != "" {
		t.Errorf("ManifestDate = %q, want unchanged", state.ManifestDate)
	}
}
