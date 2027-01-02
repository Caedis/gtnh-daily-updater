package cmd

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

func TestExpandFlagPaths(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	fs := pflag.NewFlagSet("", pflag.ContinueOnError)
	instance := fs.String("instance-dir", "~/.local/share/instances/foo", "")
	cache := fs.String("cache-dir", ".local/relative", "") // and no log-file flag
	if err := expandFlagPaths(fs); err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, ".local", "share", "instances", "foo"); *instance != want {
		t.Errorf("instance-dir = %q, want %q", *instance, want)
	}
	if *cache != ".local/relative" {
		t.Errorf("cache-dir = %q, want unchanged relative path", *cache)
	}
}

func TestUsageArgsWrapsValidationErrors(t *testing.T) {
	wrapped := usageArgs(cobra.ExactArgs(1))
	cmd := &cobra.Command{Use: "test"}

	if err := wrapped(cmd, []string{"ok"}); err != nil {
		t.Fatalf("usageArgs returned unexpected error for valid args: %v", err)
	}

	err := wrapped(cmd, nil)
	if err == nil {
		t.Fatalf("usageArgs should return an error for invalid args")
	}
	if !isUsageError(err) {
		t.Fatalf("usageArgs error should be marked as usage error: %v", err)
	}
}

func TestIsUsageError(t *testing.T) {
	if !isUsageError(wrapUsageError(errors.New("bad args"))) {
		t.Fatalf("wrapped usage error not detected")
	}
	if !isUsageError(errors.New(`unknown command "foo" for "gtnh-daily-updater"`)) {
		t.Fatalf("unknown command error should be treated as usage error")
	}
	if isUsageError(errors.New("runtime failure")) {
		t.Fatalf("runtime failure should not be treated as usage error")
	}
}
