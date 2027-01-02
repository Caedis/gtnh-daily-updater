package extras

import (
	"context"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/caedis/gtnh-daily-updater/internal/config"
	"github.com/caedis/gtnh-daily-updater/internal/curseforge"
	"github.com/caedis/gtnh-daily-updater/internal/downloader"
	"github.com/caedis/gtnh-daily-updater/internal/github"
	"github.com/caedis/gtnh-daily-updater/internal/modrinth"
)

// catalogSource is the GTNH assets DB.
type catalogSource struct{}

func (catalogSource) check(spec config.ExtraModSpec) error { return noMatch(spec) }

func (catalogSource) find(ctx context.Context, name string, spec config.ExtraModSpec, l Lookup) (Mod, error) {
	version := spec.Version
	if version == "" {
		latest := l.DB.LatestVersion
		if l.Latest {
			latest = l.DB.LatestNonPreVersion
		}
		var err error
		if version, err = latest(name); err != nil {
			return Mod{}, err
		}
	}
	dl, err := l.DB.Download(ctx, name, version, l.GithubToken)
	return Mod{Version: version, Download: dl}, err
}

// githubSource is the releases of a GitHub repository, pinned with --version.
type githubSource struct{ repo string }

var repoPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

func parseGitHub(raw string) (source, error) {
	if !repoPattern.MatchString(raw) {
		return nil, fmt.Errorf("invalid GitHub repository %q: expected Owner/Repo", raw)
	}
	return githubSource{repo: raw}, nil
}

func (githubSource) check(spec config.ExtraModSpec) error {
	_, err := compileMatch(spec)
	return err
}

func (s githubSource) find(ctx context.Context, _ string, spec config.ExtraModSpec, l Lookup) (Mod, error) {
	match, err := compileMatch(spec)
	if err != nil {
		return Mod{}, err
	}
	apiURL := "https://api.github.com/repos/" + s.repo + "/releases/latest"
	if spec.Version != "" {
		apiURL = "https://api.github.com/repos/" + s.repo + "/releases/tags/" + spec.Version
	}
	var release github.Release
	if err := github.FetchJSONPreferToken(ctx, apiURL, l.GithubToken, &release); err != nil {
		return Mod{}, fmt.Errorf("fetching GitHub release %s: %w", apiURL, err)
	}

	var asset *github.ReleaseAsset
	if match != nil {
		asset = github.PickJarMatching(release.Assets, match)
	} else {
		asset = github.PickPrimaryJar(release.Assets, release.TagName)
	}
	if asset == nil {
		candidates := strings.Join(github.JarAssetNames(release.Assets), ", ")
		if match != nil {
			return Mod{}, fmt.Errorf("match pattern %q did not uniquely identify a jar in release %s of %s; candidates: %s", spec.Match, release.TagName, s.repo, candidates)
		}
		return Mod{}, fmt.Errorf("no primary .jar asset found in release %s of %s, pick one with --match; candidates: %s", release.TagName, s.repo, candidates)
	}

	dl := downloader.Download{URL: strings.TrimSpace(asset.BrowserDownloadURL), Filename: asset.Name}
	if apiURL := strings.TrimSpace(asset.URL); apiURL != "" && l.GithubToken != "" {
		dl.URL, dl.AnonURL, dl.IsGitHubAPI = apiURL, dl.URL, true
	}
	if dl.URL == "" {
		return Mod{}, fmt.Errorf("release asset %s has no download URL", asset.Name)
	}
	if sha, ok := strings.CutPrefix(asset.Digest, "sha256:"); ok && sha != "" {
		dl.ExpectedHash, dl.HashAlgo = sha, "sha256"
	}
	return Mod{Version: release.TagName, Download: dl}, nil
}

// curseforgeSource is a CurseForge project, pinned with a file ID.
type curseforgeSource struct {
	projectID, fileID int
	channel           int
}

func parseCurseForge(raw string) (source, error) {
	p, err := parseProject(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid CurseForge source: %w", err)
	}
	s := curseforgeSource{channel: p.channel}
	if s.projectID, err = strconv.Atoi(p.id); err != nil || s.projectID <= 0 {
		return nil, fmt.Errorf("invalid CurseForge project ID %q: must be a positive integer", p.id)
	}
	if p.pin != "" {
		if s.fileID, err = strconv.Atoi(p.pin); err != nil || s.fileID <= 0 {
			return nil, fmt.Errorf("invalid CurseForge file ID %q: must be a positive integer", p.pin)
		}
	}
	return s, nil
}

func (s curseforgeSource) check(spec config.ExtraModSpec) error {
	return noVersion(spec, fmt.Sprintf("curseforge:%d/<file ID>", s.projectID))
}

func (s curseforgeSource) find(ctx context.Context, _ string, _ config.ExtraModSpec, l Lookup) (Mod, error) {
	if l.CurseForgeKey == "" {
		return Mod{}, ErrNoCurseForgeKey
	}
	var file curseforge.File
	var err error
	if s.fileID != 0 {
		file, err = curseforge.FetchFile(ctx, s.projectID, s.fileID, l.CurseForgeKey)
	} else {
		file, err = curseforge.FetchLatestFile(ctx, s.projectID, curseforge.GTNHGameVersion, l.CurseForgeKey, s.channel)
	}
	if err != nil {
		return Mod{}, err
	}
	url, err := curseforge.ResolveDownloadURL(ctx, s.projectID, file, l.CurseForgeKey)
	if err != nil {
		return Mod{}, err
	}
	dl := downloader.Download{URL: url, Filename: file.FileName}
	if sha := file.SHA1(); sha != "" {
		dl.ExpectedHash, dl.HashAlgo = sha, "sha1"
	}
	return Mod{Version: strconv.Itoa(file.ID), Download: dl}, nil
}

// modrinthSource is a Modrinth project, pinned with a version ID.
type modrinthSource struct{ project }

func parseModrinth(raw string) (source, error) {
	p, err := parseProject(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid Modrinth source: %w", err)
	}
	return modrinthSource{p}, nil
}

func (s modrinthSource) check(spec config.ExtraModSpec) error {
	return noVersion(spec, "modrinth:"+s.id+"/<version ID>")
}

func (s modrinthSource) find(ctx context.Context, _ string, _ config.ExtraModSpec, _ Lookup) (Mod, error) {
	var version modrinth.Version
	var err error
	if s.pin != "" {
		version, err = modrinth.FetchVersion(ctx, s.pin)
	} else {
		version, err = modrinth.FetchLatestVersion(ctx, s.id, modrinth.GTNHGameVersion, modrinth.GTNHLoader, s.channel)
	}
	if err != nil {
		return Mod{}, err
	}
	file, err := modrinth.PrimaryFile(version)
	if err != nil {
		return Mod{}, err
	}
	dl := downloader.Download{URL: file.URL, Filename: file.Filename}
	if file.Hashes.SHA512 != "" {
		dl.ExpectedHash, dl.HashAlgo = file.Hashes.SHA512, "sha512"
	}
	return Mod{Version: version.ID, Download: dl}, nil
}

// urlSource is a direct download. Changing --version downloads it again.
type urlSource struct{ url *url.URL }

func parseURL(raw string) (source, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid URL: %w", err)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("invalid URL %q: no host", raw)
	}
	return urlSource{u}, nil
}

func (urlSource) check(spec config.ExtraModSpec) error { return noMatch(spec) }

func (s urlSource) find(_ context.Context, name string, spec config.ExtraModSpec, _ Lookup) (Mod, error) {
	// The mod scan only recognizes names ending in .jar.
	filename := path.Base(s.url.Path)
	if path.Ext(filename) != ".jar" {
		filename = name + ".jar"
	}
	version := spec.Version
	if version == "" {
		version = spec.Source
	}
	return Mod{Version: version, Download: downloader.Download{URL: spec.Source, Filename: filename}}, nil
}
