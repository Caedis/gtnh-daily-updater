package cmd

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/caedis/gtnh-daily-updater/internal/logging"
	"github.com/caedis/gtnh-daily-updater/internal/profile"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// isolateDirs points the config and cache directories at a temp directory.
func isolateDirs(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"HOME", "USERPROFILE", "APPDATA", "LocalAppData", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME"} {
		t.Setenv(name, dir)
	}
	return dir
}

// execute runs the CLI with args and resets every flag afterwards.
func execute(t *testing.T, args ...string) error {
	t.Helper()
	rootCmd.SetArgs(args)
	err := rootCmd.Execute()
	_ = logging.Close()
	resetFlags(rootCmd)
	return err
}

func resetFlags(cmd *cobra.Command) {
	reset := func(f *pflag.Flag) {
		_ = f.Value.Set(f.DefValue)
		f.Changed = false
	}
	cmd.Flags().VisitAll(reset)
	cmd.PersistentFlags().VisitAll(reset)
	for _, sub := range cmd.Commands() {
		resetFlags(sub)
	}
}

func TestUpdateAllOptions(t *testing.T) {
	yes, no, four := true, false, 4
	dir, cache := "inst", "profile-cache"
	p := &profile.Profile{InstanceDir: &dir, Latest: &yes, NoCache: &yes, Concurrency: &four, CacheDir: &cache}

	cli := pflag.NewFlagSet("", pflag.ContinueOnError)
	var ignored profileRun
	ignored.addFlags(cli)
	if err := cli.Parse([]string{"--latest=false", "--cache-dir=flag-cache", "--dry-run"}); err != nil {
		t.Fatal(err)
	}

	run, err := newProfileRun(cli, p)
	if err != nil {
		t.Fatal(err)
	}
	o := run.opts
	if o.InstanceDir != "inst" || o.Latest || o.CacheDir != "flag-cache" || !o.DryRun {
		t.Errorf("flags must win over the profile: %+v", o)
	}
	if !o.NoCache || o.Concurrency != 4 {
		t.Errorf("the profile must win over defaults: %+v", o)
	}

	// Nothing carries over from the profile before.
	run, err = newProfileRun(cli, &profile.Profile{InstanceDir: &dir, Verbose: &no})
	if err != nil {
		t.Fatal(err)
	}
	if o := run.opts; o.NoCache || o.Concurrency != 6 {
		t.Errorf("second profile = %+v, want defaults", o)
	}
}

func TestUpdateAllLogsToProfileFile(t *testing.T) {
	dir := isolateDirs(t)
	mainLog := filepath.Join(dir, "main.log")
	for _, name := range []string{"a", "b"} {
		// Not initialized, so the update itself fails.
		inst, log := filepath.Join(dir, name), filepath.Join(dir, name+".log")
		p := &profile.Profile{InstanceDir: &inst}
		if name == "a" {
			p.LogFile = &log
		}
		if err := profile.Save(name, p); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) string {
		data, err := os.ReadFile(path)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return string(data)
	}

	if err := execute(t, "update-all", "a", "b"); err == nil {
		t.Fatal("want an error for uninitialized instances")
	}
	if out := read(filepath.Join(dir, "a.log")); !strings.Contains(out, `Profile "a"`) || strings.Contains(out, `Profile "b"`) || strings.Contains(out, "Summary") {
		t.Errorf("a.log must hold only its own run:\n%s", out)
	}

	if err := os.Remove(filepath.Join(dir, "a.log")); err != nil {
		t.Fatal(err)
	}
	if err := execute(t, "update-all", "a", "b", "--log-file", mainLog); err == nil {
		t.Fatal("want an error for uninitialized instances")
	}
	if out := read(mainLog); !strings.Contains(out, `Profile "a"`) || !strings.Contains(out, `Profile "b"`) || !strings.Contains(out, "Summary") {
		t.Errorf("--log-file must hold everything:\n%s", out)
	}
	if out := read(filepath.Join(dir, "a.log")); out != "" {
		t.Errorf("a.log was written despite --log-file:\n%s", out)
	}
}

func TestUpdateAllRejectsProfileFlag(t *testing.T) {
	isolateDirs(t)
	err := execute(t, "update-all", "a", "--profile", "a")
	if var1 := new(usageError); !errors.As(err, &var1) || !strings.Contains(err.Error(), "--profile") {
		t.Errorf("err = %v, want a usage error about --profile", err)
	}
}

func TestProfileCreate(t *testing.T) {
	dir := isolateDirs(t)
	t.Chdir(dir)
	if err := execute(t, "profile", "create", "p", "-d", "inst", "--side", "client", "--mode", "daily", "--cache-dir", "cache", "--concurrency", "3", "--latest=false"); err != nil {
		t.Fatal(err)
	}
	p, err := profile.Load("p")
	if err != nil {
		t.Fatal(err)
	}
	if p.InstanceDir == nil || !filepath.IsAbs(*p.InstanceDir) || filepath.Base(*p.InstanceDir) != "inst" || p.CacheDir == nil || !filepath.IsAbs(*p.CacheDir) {
		t.Errorf("paths must be saved in full: %+v", p)
	}
	if p.Side == nil || *p.Side != "client" || p.Concurrency == nil || *p.Concurrency != 3 || p.Latest == nil || *p.Latest {
		t.Errorf("profile = %+v", p)
	}
	if p.NoCache != nil || p.Verbose != nil || p.LogFile != nil {
		t.Errorf("options that were not given must not be saved: %+v", p)
	}

	for _, args := range [][]string{{"--side", "banana"}, {"--mode", "weekly"}} {
		if err := execute(t, append([]string{"profile", "create", "bad"}, args...)...); err == nil {
			t.Errorf("%v: want an error", args)
		}
	}
	if _, err := profile.Load("bad"); err == nil {
		t.Error("an invalid profile was saved")
	}
}

// Every profile setting must be available where profiles are used.
func TestProfileSettingsHaveFlags(t *testing.T) {
	for _, name := range profile.Settings() {
		if profileCreateCmd.Flags().Lookup(name) == nil && rootCmd.PersistentFlags().Lookup(name) == nil {
			t.Errorf("profile create has no --%s", name)
		}
		if name == "side" || name == "mode" {
			continue
		}
		for _, cmd := range []*cobra.Command{updateCmd, updateAllCmd} {
			if cmd.Flags().Lookup(name) == nil && rootCmd.PersistentFlags().Lookup(name) == nil {
				t.Errorf("%s has no --%s", cmd.Name(), name)
			}
		}
	}
}
