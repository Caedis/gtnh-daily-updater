package extras

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/caedis/gtnh-daily-updater/internal/assets"
	"github.com/caedis/gtnh-daily-updater/internal/config"
)

func TestParseSource(t *testing.T) {
	for raw, want := range map[string]source{
		"":                             catalogSource{},
		"github:Owner/Repo.x":          githubSource{"Owner/Repo.x"},
		"curseforge:238222":            curseforgeSource{238222, 0, 1},
		"curseforge:238222@beta":       curseforgeSource{238222, 0, 2},
		"curseforge:238222@ALPHA":      curseforgeSource{238222, 0, 3},
		"curseforge:238222/4586932":    curseforgeSource{238222, 4586932, 1},
		"modrinth:journeymap":          modrinthSource{project{"journeymap", "", 1}},
		"modrinth:journeymap@release":  modrinthSource{project{"journeymap", "", 1}},
		"modrinth:journeymap/abc123":   modrinthSource{project{"journeymap", "abc123", 1}},
		"modrinth: journeymap@beta ":   modrinthSource{project{"journeymap", "", 2}},
		"gitlab:x/y":                   nil,
		"just-a-name":                  nil,
		":x":                           nil,
		"github:repo":                  nil,
		"github:a/b/c":                 nil,
		"curseforge:abc":               nil,
		"curseforge:0":                 nil,
		"curseforge:1/-5":              nil,
		"curseforge:1/abc":             nil,
		"curseforge:1@stable":          nil,
		"curseforge:1/2@beta":          nil,
		"modrinth:":                    nil,
		"modrinth:journeymap/":         nil,
		"modrinth:/abc":                nil,
		"modrinth:@beta":               nil,
		"modrinth:journeymap/abc@beta": nil,
		"https:///mod.jar":             nil,
	} {
		got, err := parseSource(raw)
		if (err != nil) != (want == nil) || got != want {
			t.Errorf("parseSource(%q) = %#v, %v; want %#v", raw, got, err, want)
		}
	}
}

func TestCheck(t *testing.T) {
	for _, tt := range []struct {
		spec config.ExtraModSpec
		want string // part of the error, empty for none
	}{
		{config.ExtraModSpec{Version: "1.0"}, ""},
		{config.ExtraModSpec{Source: "github:a/b", Version: "1.0", Match: `x\.jar$`}, ""},
		{config.ExtraModSpec{Source: "https://example.test/a.jar", Version: "1.0"}, ""},
		{config.ExtraModSpec{Source: "github:a/b", Match: "("}, "regex"},
		{config.ExtraModSpec{Match: "x"}, "--match"},
		{config.ExtraModSpec{Source: "modrinth:a", Match: "x"}, "--match"},
		{config.ExtraModSpec{Source: "curseforge:12", Version: "1.0"}, "curseforge:12/<file ID>"},
		{config.ExtraModSpec{Source: "modrinth:a", Version: "1.0"}, "modrinth:a/<version ID>"},
		{config.ExtraModSpec{Source: "ftp://a/b"}, "invalid source"},
	} {
		err := Check(tt.spec)
		if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("Check(%+v) = %v, want %q", tt.spec, err, tt.want)
		}
	}
}

// serve answers each "host/path" with its body, and 404 otherwise.
func serve(t *testing.T, bodies map[string]string) *[]*http.Request {
	t.Helper()
	var requests []*http.Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r)
		body, ok := bodies[r.Header.Get("X-Test-Host")+r.URL.Path]
		if !ok || r.Header.Get("Authorization") == "token expired" {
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
	// Every client uses the default transport, whichever package holds it.
	old := http.DefaultTransport
	http.DefaultTransport = redirect{u.Host, old}
	t.Cleanup(func() { http.DefaultTransport = old })
	return &requests
}

type redirect struct {
	host string
	next http.RoundTripper
}

func (r redirect) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("X-Test-Host", req.URL.Host)
	req.URL.Scheme, req.URL.Host = "http", r.host
	return r.next.RoundTrip(req)
}

const release = `{"tag_name":"v1.2","assets":[
	{"name":"mod-1.2.jar","url":"https://api.github.com/asset","browser_download_url":"https://github.com/mod.jar","digest":"sha256:abc"},
	{"name":"mod-1.2-dev.jar","url":"https://api.github.com/dev","browser_download_url":"https://github.com/dev.jar"}]}`

func TestFind(t *testing.T) {
	serve(t, map[string]string{
		"api.github.com/repos/a/b/releases/latest":    release,
		"api.github.com/repos/a/b/releases/tags/v1.2": release,
		"api.curseforge.com/v1/mods/12/files": `{"data":[
			{"id":7,"fileName":"old.jar","downloadUrl":"https://cf.test/old.jar","releaseType":1},
			{"id":9,"fileName":"beta.jar","downloadUrl":"https://cf.test/beta.jar","releaseType":2}]}`,
		"api.curseforge.com/v1/mods/12/files/5":              `{"data":{"id":5,"fileName":"pin.jar","hashes":[{"algo":1,"value":"s1"}]}}`,
		"api.curseforge.com/v1/mods/12/files/5/download-url": `{"data":"https://cf.test/pin.jar"}`,
		"api.modrinth.com/v2/project/jm/version": `[
			{"id":"R","version_type":"release","date_published":"2026-01-01T00:00:00Z","files":[{"url":"https://mr.test/r.jar","filename":"r.jar","hashes":{"sha512":"s5"}}]},
			{"id":"B","version_type":"beta","date_published":"2026-02-01T00:00:00Z","files":[{"url":"https://mr.test/b.jar","filename":"b.jar"}]}]`,
		"api.modrinth.com/v2/version/P": `{"id":"P","files":[{"url":"https://mr.test/p.jar","filename":"p.jar"}]}`,
	})
	type want struct{ version, url, file, algo, hash string }
	for _, tt := range []struct {
		name string
		spec config.ExtraModSpec
		want want // zero for an error
	}{
		{"github latest", config.ExtraModSpec{Source: "github:a/b"}, want{"v1.2", "https://github.com/mod.jar", "mod-1.2.jar", "sha256", "abc"}},
		{"github tag and match", config.ExtraModSpec{Source: "github:a/b", Version: "v1.2", Match: `-dev\.jar$`}, want{"v1.2", "https://github.com/dev.jar", "mod-1.2-dev.jar", "", ""}},
		{"github ambiguous match", config.ExtraModSpec{Source: "github:a/b", Match: "mod"}, want{}},
		{"github missing tag", config.ExtraModSpec{Source: "github:a/b", Version: "v9"}, want{}},
		{"curseforge latest", config.ExtraModSpec{Source: "curseforge:12"}, want{"7", "https://cf.test/old.jar", "old.jar", "", ""}},
		{"curseforge beta", config.ExtraModSpec{Source: "curseforge:12@beta"}, want{"9", "https://cf.test/beta.jar", "beta.jar", "", ""}},
		{"curseforge pin", config.ExtraModSpec{Source: "curseforge:12/5"}, want{"5", "https://cf.test/pin.jar", "pin.jar", "sha1", "s1"}},
		{"saved version is ignored", config.ExtraModSpec{Source: "curseforge:12", Version: "9"}, want{"7", "https://cf.test/old.jar", "old.jar", "", ""}},
		{"modrinth latest", config.ExtraModSpec{Source: "modrinth:jm"}, want{"R", "https://mr.test/r.jar", "r.jar", "sha512", "s5"}},
		{"modrinth alpha", config.ExtraModSpec{Source: "modrinth:jm@alpha"}, want{"B", "https://mr.test/b.jar", "b.jar", "", ""}},
		{"modrinth pin", config.ExtraModSpec{Source: "modrinth:jm/P"}, want{"P", "https://mr.test/p.jar", "p.jar", "", ""}},
		{"url", config.ExtraModSpec{Source: "https://e.test/a%2Bb.jar?token=1#x"}, want{"https://e.test/a%2Bb.jar?token=1#x", "https://e.test/a%2Bb.jar?token=1#x", "a+b.jar", "", ""}},
		{"url without jar name", config.ExtraModSpec{Source: "https://e.test/download?id=5", Version: "2"}, want{"2", "https://e.test/download?id=5", "Mod.jar", "", ""}},
		{"url without path", config.ExtraModSpec{Source: "https://e.test"}, want{"https://e.test", "https://e.test", "Mod.jar", "", ""}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			mod, err := Find(t.Context(), "Mod", tt.spec, Lookup{CurseForgeKey: "key"})
			dl := mod.Download
			if got := (want{mod.Version, dl.URL, dl.Filename, dl.HashAlgo, dl.ExpectedHash}); got != tt.want || (err != nil) != (tt.want == want{}) {
				t.Errorf("got %+v, %v\nwant %+v", got, err, tt.want)
			}
			if err == nil && dl.ModName != "Mod" {
				t.Errorf("ModName = %q", dl.ModName)
			}
		})
	}
}

func TestFindGitHubToken(t *testing.T) {
	requests := serve(t, map[string]string{"api.github.com/repos/a/b/releases/latest": release})
	for token, lookups := range map[string]int{"good": 1, "expired": 2} {
		*requests = nil
		mod, err := Find(t.Context(), "Angelica", config.ExtraModSpec{Source: "github:a/b"}, Lookup{GithubToken: token})
		if err != nil {
			t.Fatal(err)
		}
		if len(*requests) != lookups || (*requests)[0].Header.Get("Authorization") != "token "+token {
			t.Errorf("%s token: %d lookups, want %d starting with the token", token, len(*requests), lookups)
		}
		dl := mod.Download
		if dl.URL != "https://api.github.com/asset" || !dl.IsGitHubAPI || dl.AnonURL != "https://github.com/mod.jar" {
			t.Errorf("%s token: download = %+v", token, dl)
		}
		if dl.MavenFallback != nil {
			t.Error("github: extra must not fall back to Maven")
		}
	}
}

func TestFindCurseForgeNeedsKey(t *testing.T) {
	_, err := Find(t.Context(), "Mod", config.ExtraModSpec{Source: "curseforge:12"}, Lookup{})
	if !errors.Is(err, ErrNoCurseForgeKey) {
		t.Errorf("err = %v, want ErrNoCurseForgeKey", err)
	}
}

func TestFindCatalogPinWins(t *testing.T) {
	db := &assets.AssetsDB{Mods: []assets.AssetEntry{{
		Name: "Mod", Source: "external", LatestVersion: "2.0",
		Versions: []assets.VersionAsset{
			{VersionTag: "2.0", Filename: "m2.jar", DownloadURL: "https://cdn.test/m2.jar"},
			{VersionTag: "1.0", Filename: "m1.jar", DownloadURL: "https://cdn.test/m1.jar"},
		},
	}}}
	db.BuildIndex()
	for _, latest := range []bool{false, true} {
		for pin, want := range map[string]string{"": "2.0", "1.0": "1.0"} {
			mod, err := Find(t.Context(), "Mod", config.ExtraModSpec{Version: pin}, Lookup{DB: db, Latest: latest})
			if err != nil || mod.Version != want {
				t.Errorf("latest=%v pin=%q: version %q, %v; want %q", latest, pin, mod.Version, err, want)
			}
		}
	}
	if _, err := Find(t.Context(), "Missing", config.ExtraModSpec{}, Lookup{DB: db}); err == nil {
		t.Error("unknown mod: want an error")
	}
}
