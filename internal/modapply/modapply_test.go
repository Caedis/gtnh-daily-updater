package modapply

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/caedis/gtnh-daily-updater/internal/config"
	"github.com/caedis/gtnh-daily-updater/internal/diff"
	"github.com/caedis/gtnh-daily-updater/internal/downloader"
	"github.com/caedis/gtnh-daily-updater/internal/fileutil"
)

// fixture is an instance with the given files and a server that answers every
// request with the body registered for its file name, or 404.
type fixture struct {
	t    *testing.T
	dir  string
	body map[string]string
}

type rewriteHost struct{ host string }

func (r rewriteHost) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.URL.Scheme, req.URL.Host = "http", r.host
	return http.DefaultTransport.RoundTrip(req)
}

func newFixture(t *testing.T, files map[string]string) *fixture {
	t.Helper()
	f := &fixture{t: t, dir: t.TempDir(), body: map[string]string{}}
	for name, body := range files {
		path := filepath.Join(f.dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := f.body[filepath.Base(r.URL.Path)]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	old := http.DefaultClient
	http.DefaultClient = &http.Client{Transport: rewriteHost{u.Host}}
	t.Cleanup(func() { http.DefaultClient = old })
	return f
}

// request builds the request for changes; new versions download <name>-<version>.jar.
func (f *fixture) request(side string, installed map[string]config.InstalledMod, changes ...diff.ModChange) Request {
	downloads := map[string]downloader.Download{}
	for _, c := range changes {
		name := c.Name + "-" + c.NewVersion + ".jar"
		downloads[c.Name] = downloader.Download{
			URL: "https://example.test/" + name, Filename: name, ModName: c.Name,
			// A fallback makes a 404 fail at once instead of after the retry waits.
			MavenFallback: func(context.Context) (string, string, error) { return "", "", errors.New("no fallback") },
		}
	}
	return Request{InstanceDir: f.dir, GameDir: f.dir, Side: side, Changes: changes, Downloads: downloads, Installed: installed}
}

// wantFiles checks every file in the instance, so leftovers fail too.
func (f *fixture) wantFiles(want map[string]string) {
	f.t.Helper()
	got := map[string]string{}
	err := filepath.WalkDir(f.dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		rel, _ := filepath.Rel(f.dir, path)
		got[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil {
		f.t.Fatal(err)
	}
	if !maps.Equal(got, want) {
		f.t.Errorf("files = %v\nwant    %v", got, want)
	}
	if exists(filepath.Join(f.dir, stagingDir)) {
		f.t.Error("staging directory left behind")
	}
}

func TestApplyReplacesMods(t *testing.T) {
	f := newFixture(t, map[string]string{
		"mods/A-1.jar":                  "old A",
		"mods/B-1.jar.disabled":         "old B",
		"mods/C-1.jar":                  "old C",
		"mods/user.jar":                 "user",
		stagingDir + "/old/0-stale.jar": "from a killed run",
	})
	f.body = map[string]string{"A-2.jar": "new A", "B-2.jar": "new B", "D-1.jar": "new D"}
	installed := map[string]config.InstalledMod{
		"A": {Version: "1", Filename: "A-1.jar"},
		"B": {Version: "1", Filename: "B-1.jar.disabled"},
		"C": {Version: "1", Filename: "C-1.jar"},
	}
	got, err := Apply(t.Context(), f.request("client", installed,
		diff.ModChange{Name: "A", Type: diff.Updated, NewVersion: "2", Side: "BOTH"},
		diff.ModChange{Name: "B", Type: diff.Updated, NewVersion: "2", Side: "BOTH"},
		diff.ModChange{Name: "C", Type: diff.Removed},
		diff.ModChange{Name: "D", Type: diff.Added, NewVersion: "1", Side: "CLIENT"},
	))
	if err != nil {
		t.Fatal(err)
	}
	f.wantFiles(map[string]string{
		"mods/A-2.jar": "new A", "mods/B-2.jar.disabled": "new B", "mods/D-1.jar": "new D", "mods/user.jar": "user",
	})
	want := map[string]config.InstalledMod{
		"A": {Version: "2", Filename: "A-2.jar", RawFilename: "A-2.jar", Side: "BOTH"},
		"B": {Version: "2", Filename: "B-2.jar.disabled", RawFilename: "B-2.jar", Side: "BOTH"},
		"D": {Version: "1", Filename: "D-1.jar", RawFilename: "D-1.jar", Side: "CLIENT"},
	}
	if !maps.Equal(got.Mods, want) {
		t.Errorf("mods = %+v\nwant   %+v", got.Mods, want)
	}
	if installed["A"].Version != "1" {
		t.Error("Apply changed the caller's installed mods")
	}
}

func TestApplyFailedDownloadChangesNothing(t *testing.T) {
	files := map[string]string{"mods/A-1.jar": "old A", "mods/B-1.jar": "old B", "mods/C-1.jar": "old C"}
	f := newFixture(t, files)
	f.body = map[string]string{"A-2.jar": "new A"}
	_, err := Apply(t.Context(), f.request("client",
		map[string]config.InstalledMod{"A": {Filename: "A-1.jar"}, "B": {Filename: "B-1.jar"}, "C": {Filename: "C-1.jar"}},
		diff.ModChange{Name: "A", Type: diff.Updated, NewVersion: "2"},
		diff.ModChange{Name: "B", Type: diff.Updated, NewVersion: "2"},
		diff.ModChange{Name: "C", Type: diff.Removed},
	))
	if err == nil {
		t.Fatal("want an error")
	}
	f.wantFiles(files)
}

func TestApplyFailedSwapRestoresJars(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs directory permissions")
	}
	// B cannot be moved out of its read-only directory.
	files := map[string]string{"mods/A-1.jar": "old A", "mods/ro/B-1.jar": "old B"}
	f := newFixture(t, files)
	f.body = map[string]string{"A-2.jar": "new A", "B-2.jar": "new B"}
	ro := filepath.Join(f.dir, "mods", "ro")
	if err := os.Chmod(ro, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(ro, 0o755) })
	_, err := Apply(t.Context(), f.request("client",
		map[string]config.InstalledMod{"A": {Filename: "A-1.jar"}, "B": {Filename: "ro/B-1.jar"}},
		diff.ModChange{Name: "A", Type: diff.Updated, NewVersion: "2"},
		diff.ModChange{Name: "B", Type: diff.Updated, NewVersion: "2"},
	))
	if err == nil {
		t.Fatal("want an error")
	}
	f.wantFiles(files)
}

// A renamed mod can be added under the jar name its removed predecessor used.
func TestApplyJarNameChangesOwner(t *testing.T) {
	f := newFixture(t, map[string]string{"mods/A-2.jar": "old"})
	f.body = map[string]string{"A-2.jar": "new"}
	_, err := Apply(t.Context(), f.request("client", map[string]config.InstalledMod{"Z": {Filename: "A-2.jar"}},
		diff.ModChange{Name: "A", Type: diff.Added, NewVersion: "2"},
		diff.ModChange{Name: "Z", Type: diff.Removed},
	))
	if err != nil {
		t.Fatal(err)
	}
	f.wantFiles(map[string]string{"mods/A-2.jar": "new"})
}

func TestApplyFixesFilenames(t *testing.T) {
	const raw = "Carpenter's Blocks v3.3.8.2.jar"
	want := fileutil.SanitizeFilename(raw)
	f := newFixture(t, map[string]string{"mods/legacy.jar": "jar", "mods/custom.jar": "stale", "mods/1.7.10/D-1.jar": "D"})
	got, err := Apply(t.Context(), f.request("client", map[string]config.InstalledMod{
		"Carpenters Blocks": {Version: "3.3.8.2", Filename: "legacy.jar", RawFilename: raw},
		"D":                 {Version: "1", Filename: "1.7.10/D-1.jar", RawFilename: "D-1.jar"},
		// Stale entries have no version and keep their name.
		"buildcraft": {Filename: "custom.jar", RawFilename: "buildcraft-7.jar"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	f.wantFiles(map[string]string{"mods/" + want: "jar", "mods/custom.jar": "stale", "mods/1.7.10/D-1.jar": "D"})
	if name := got.Mods["Carpenters Blocks"].Filename; name != want {
		t.Errorf("Filename = %q, want %q", name, want)
	}
}

func multimcZip(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range []string{"libraries/lwjgl3ify-2-forgePatches.jar", "mmc-pack.json"} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte("new")); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestApplyClientLibrary(t *testing.T) {
	files := map[string]string{
		"mods/lwjgl3ify-1.jar": "old", "libraries/lwjgl3ify-1-forgePatches.jar": "old", "mmc-pack.json": "old",
	}
	for name, zipBody := range map[string]string{"installed": multimcZip(t), "broken zip restores jars": "not a zip"} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, files)
			f.body = map[string]string{"lwjgl3ify-2.jar": "new", "lwjgl3ify-2-multimc.zip": zipBody}
			got, err := Apply(t.Context(), f.request("client", map[string]config.InstalledMod{"lwjgl3ify": {Version: "1", Filename: "lwjgl3ify-1.jar"}},
				diff.ModChange{Name: "lwjgl3ify", Type: diff.Updated, NewVersion: "2"}))
			if zipBody == "not a zip" {
				if err == nil {
					t.Fatal("want an error")
				}
				f.wantFiles(files)
				return
			}
			if err != nil || got.LibraryVersion != "2" {
				t.Fatalf("version %q, err %v", got.LibraryVersion, err)
			}
			f.wantFiles(map[string]string{
				"mods/lwjgl3ify-2.jar": "new", "libraries/lwjgl3ify-2-forgePatches.jar": "new", "mmc-pack.json": "new",
			})
		})
	}
}

func TestLibraryUpdate(t *testing.T) {
	change := func(kind diff.ChangeType) []diff.ModChange {
		return []diff.ModChange{{Name: "lwjgl3ify", Type: kind, NewVersion: "2"}}
	}
	for _, tt := range []struct {
		name     string
		exists   bool
		recorded string
		changes  []diff.ModChange
		version  string
		needed   bool
	}{
		{"not installed", true, "1", nil, "", false},
		{"removed", true, "1", change(diff.Removed), "", false},
		{"updated", true, "1", change(diff.Updated), "2", true},
		{"updated, unrecorded", true, "", change(diff.Updated), "2", true},
		{"in step", true, "2", change(diff.Unchanged), "2", false},
		{"out of step", true, "1", change(diff.Unchanged), "2", true},
		{"unrecorded, library there", true, "", change(diff.Unchanged), "2", false},
		{"unrecorded, library missing", false, "", change(diff.Unchanged), "2", true},
	} {
		for side, path := range map[string]string{"client": "libraries/lwjgl3ify-1-forgePatches.jar", "server": "lwjgl3ify-forgePatches.jar"} {
			t.Run(tt.name+" "+side, func(t *testing.T) {
				files := map[string]string{}
				if tt.exists {
					files[path] = "library"
				}
				f := newFixture(t, files)
				version, needed := LibraryUpdate(f.dir, side, tt.recorded, tt.changes)
				if version != tt.version || needed != tt.needed {
					t.Errorf("got %q, %v; want %q, %v", version, needed, tt.version, tt.needed)
				}
			})
		}
	}
}
