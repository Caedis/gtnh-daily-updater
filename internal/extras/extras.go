// Package extras reads, checks and looks up extra mods: mods the user adds on
// top of, or instead of, the pack's.
package extras

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/caedis/gtnh-daily-updater/internal/assets"
	"github.com/caedis/gtnh-daily-updater/internal/config"
	"github.com/caedis/gtnh-daily-updater/internal/downloader"
	"github.com/caedis/gtnh-daily-updater/internal/logging"
)

// ErrNoCurseForgeKey means a CurseForge extra could not be looked up without a key.
var ErrNoCurseForgeKey = errors.New("CURSEFORGE_API_KEY is required for CurseForge mods (set via env or --curseforge-key)")

// Lookup holds what sources need to find a mod.
type Lookup struct {
	// DB is only needed for extras without a source.
	DB            *assets.AssetsDB
	GithubToken   string
	CurseForgeKey string
	// Latest prefers stable versions for unpinned mods from the assets DB.
	Latest bool
}

// Mod is the version of an extra mod to install.
type Mod struct {
	Version  string
	Download downloader.Download
}

// source is where an extra mod comes from.
type source interface {
	// check reports options of spec that the source does not support.
	check(spec config.ExtraModSpec) error
	find(ctx context.Context, name string, spec config.ExtraModSpec, l Lookup) (Mod, error)
}

// Check reports whether spec is well formed, without looking anything up.
func Check(spec config.ExtraModSpec) error {
	src, err := parseSource(spec.Source)
	if err != nil {
		return err
	}
	return src.check(spec)
}

// Find looks up the version of an extra mod to install and its download.
func Find(ctx context.Context, name string, spec config.ExtraModSpec, l Lookup) (Mod, error) {
	src, err := parseSource(spec.Source)
	if err != nil {
		return Mod{}, err
	}
	// Extras saved before these checks existed keep working without the option.
	if err := src.check(spec); err != nil {
		logging.Infof("  Warning: extra mod %s: %v\n", name, err)
	}
	mod, err := src.find(ctx, name, spec, l)
	if err != nil {
		return Mod{}, err
	}
	mod.Download.ModName = name
	logging.Debugf("Verbose: found extra mod %s source=%q version=%s filename=%s\n", name, spec.Source, mod.Version, mod.Download.Filename)
	return mod, nil
}

func parseSource(raw string) (source, error) {
	kind, rest, _ := strings.Cut(raw, ":")
	switch kind {
	case "":
		if raw == "" {
			return catalogSource{}, nil
		}
	case "github":
		return parseGitHub(rest)
	case "curseforge":
		return parseCurseForge(rest)
	case "modrinth":
		return parseModrinth(rest)
	case "http", "https":
		return parseURL(raw)
	}
	return nil, fmt.Errorf("invalid source %q: must be empty (assets DB), github:Owner/Repo, curseforge:12345, modrinth:slug, or a URL", raw)
}

// project is a CurseForge or Modrinth source: "project", "project@channel" or "project/pin".
type project struct {
	id  string
	pin string // file or version ID, empty for the latest
	// channel is the least stable channel allowed: 1 release, 2 beta, 3 alpha.
	channel int
}

func parseProject(raw string) (project, error) {
	rest, channel, hasChannel := strings.Cut(strings.TrimSpace(raw), "@")
	id, pin, hasPin := strings.Cut(rest, "/")
	p := project{id: id, pin: pin, channel: 1}
	if id == "" || hasPin && pin == "" {
		return project{}, fmt.Errorf("expected project, project@channel or project/pin, got %q", raw)
	}
	if !hasChannel {
		return p, nil
	}
	if hasPin {
		return project{}, fmt.Errorf("channel %q cannot be combined with the pin %q", channel, pin)
	}
	switch strings.ToLower(strings.TrimSpace(channel)) {
	case "", "release":
	case "beta":
		p.channel = 2
	case "alpha":
		p.channel = 3
	default:
		return project{}, fmt.Errorf("invalid channel %q: must be release, beta, or alpha", channel)
	}
	return p, nil
}

func noMatch(spec config.ExtraModSpec) error {
	if strings.TrimSpace(spec.Match) != "" {
		return errors.New("--match only works with github:Owner/Repo sources and is ignored")
	}
	return nil
}

// noVersion is for sources that pin in the source itself, as shown by example.
func noVersion(spec config.ExtraModSpec, example string) error {
	if spec.Version != "" {
		return fmt.Errorf("--version %s is ignored for this source, pin it with --source %s", spec.Version, example)
	}
	return noMatch(spec)
}

func compileMatch(spec config.ExtraModSpec) (*regexp.Regexp, error) {
	if strings.TrimSpace(spec.Match) == "" {
		return nil, nil
	}
	re, err := regexp.Compile(spec.Match)
	if err != nil {
		return nil, fmt.Errorf("invalid --match regex %q: %w", spec.Match, err)
	}
	return re, nil
}
