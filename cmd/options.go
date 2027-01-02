package cmd

import (
	"github.com/caedis/gtnh-daily-updater/internal/profile"
	"github.com/caedis/gtnh-daily-updater/internal/updater"
	"github.com/spf13/pflag"
)

// addCacheFlags declares the options of every command that downloads.
func addCacheFlags(fs *pflag.FlagSet, o *updater.Options) {
	fs.StringVar(&o.CacheDir, "cache-dir", "", "Directory for caching downloads (default: OS user cache dir + /gtnh-daily-updater/mods/)")
	fs.BoolVar(&o.NoCache, "no-cache", false, "Disable download caching")
}

// addUpdateFlags declares the update options that profiles can set. Each needs
// a field of the same name in profile.Profile.
func addUpdateFlags(fs *pflag.FlagSet, o *updater.Options) {
	addCacheFlags(fs, o)
	fs.BoolVar(&o.Latest, "latest", false, "Use latest non-pre versions for all mods instead of manifest-pinned versions")
	fs.IntVar(&o.Concurrency, "concurrency", 6, "Number of concurrent downloads")
	fs.BoolVar(&o.NoVersionStamp, "no-version-stamp", false, "Do not write the pack version into config files, server.properties or instance.cfg")
	fs.BoolVar(&o.ResourcePacks, "resource-packs", false, "Also update client resource packs that declare a GTNHLib update source")
}

// addRunFlags declares all options of update and update-all.
func addRunFlags(fs *pflag.FlagSet, o *updater.Options) {
	addUpdateFlags(fs, o)
	fs.BoolVar(&o.DryRun, "dry-run", false, "Show what would change without modifying anything")
	fs.BoolVar(&o.Force, "force", false, "Force update even if already up to date")
}

// profileRun is how update-all runs one profile.
type profileRun struct {
	opts    updater.Options
	verbose bool
	logFile string // empty for the log of update-all itself
}

func (r *profileRun) addFlags(fs *pflag.FlagSet) {
	addRunFlags(fs, &r.opts)
	fs.BoolVar(&r.verbose, "verbose", false, "")
	fs.StringVar(&r.logFile, "log-file", "", "")
}

// newProfileRun combines the flags given on the command line with a profile:
// flags win over the profile, which wins over the defaults.
func newProfileRun(cli *pflag.FlagSet, p *profile.Profile) (*profileRun, error) {
	r := &profileRun{}
	fs := pflag.NewFlagSet("", pflag.ContinueOnError)
	r.addFlags(fs)

	var err error
	fs.VisitAll(func(f *pflag.Flag) {
		if err == nil && cli.Changed(f.Name) {
			err = fs.Set(f.Name, cli.Lookup(f.Name).Value.String())
		}
	})
	if err != nil {
		return nil, err
	}
	if err := p.Apply(fs); err != nil {
		return nil, err
	}
	r.opts.InstanceDir = *p.InstanceDir
	r.opts.GithubToken = getGithubToken()
	r.opts.CurseForgeKey = getCurseForgeKey()
	return r, nil
}
