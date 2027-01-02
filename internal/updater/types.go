package updater

import (
	"github.com/caedis/gtnh-daily-updater/internal/assets"
	"github.com/caedis/gtnh-daily-updater/internal/manifest"
)

// SharedData holds pre-fetched remote data that can be reused across
// sequential profile updates to avoid redundant network fetches.
type SharedData struct {
	Manifest *manifest.DailyManifest
	AssetsDB *assets.AssetsDB
	Mode     string
	// guide is filled by the first client update that looks it up.
	guide *guideRelease
}

type Options struct {
	InstanceDir     string
	DryRun          bool
	Force           bool
	Latest          bool
	AllowPreRelease bool
	Concurrency     int
	GithubToken     string
	CurseForgeKey   string
	CacheDir        string
	NoCache         bool
	// NoVersionStamp disables writing the pack version into config files,
	// server.properties and instance.cfg.
	NoVersionStamp bool
	// ResourcePacks enables updating client resource packs.
	ResourcePacks bool
	// Shared optionally supplies pre-fetched manifest and assets DB.
	// When non-nil, Run skips those network fetches.
	Shared *SharedData
}

type UpdateResult struct {
	// OldVersion and NewVersion hold the pack display version shown in
	// summaries, e.g. "2.9.x (Daily 648) - 2026-07-28". OldVersion falls back
	// to the config repo tag when no display version was recorded yet.
	OldVersion string
	NewVersion string
	// OldConfigVersion and NewConfigVersion hold the config repo tags.
	OldConfigVersion   string
	NewConfigVersion   string
	Added              int
	Removed            int
	Updated            int
	Unchanged          int
	ConfigUpdated      bool
	ConfigSkipped      bool
	TranslationError   error
	DefaultGuideError  error
	DefaultQuestsError error
	// ResourcePackErrors has one entry per resource pack that failed to update.
	ResourcePackErrors []error
	// StampedFiles lists pack files whose version stamp was rewritten.
	StampedFiles []string
	Skipped      []string
	// UpToDate is set when Run exited early because nothing needed doing.
	// Callers use it to decide whether to print a summary, instead of
	// re-deriving the condition from the version fields.
	UpToDate bool
}

// resolvedExtra holds download info for an extra mod resolved before download.
type resolvedExtra struct {
	URL          string
	AnonURL      string // tried without a token if URL fails
	Filename     string
	IsGitHubAPI  bool
	ExpectedHash string
	HashAlgo     string
	NoMaven      bool // set for github: extras, whose jar may not be GTNH's
}
