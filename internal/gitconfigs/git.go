package gitconfigs

import (
	"bytes"
	"context"
	"fmt"
	"github.com/caedis/gtnh-daily-updater/internal/logging"
	"os/exec"
	"runtime"
)

// IsGitAvailable reports whether git is available on PATH.
func IsGitAvailable() bool {
	_, err := exec.LookPath("git")
	return err == nil
}

// gitCommand builds a git command for dir, enabling core.longpaths on Windows.
// Commits are never signed: a user's global commit.gpgsign would add a slow
// gpg call, and maybe a passphrase prompt, to each automatic commit.
func gitCommand(ctx context.Context, dir string, args ...string) *exec.Cmd {
	if runtime.GOOS == "windows" {
		if len(args) > 0 && args[0] == "clone" {
			// clone -c persists the setting in the new repo
			args = append([]string{"clone", "-c", "core.longpaths=true"}, args[1:]...)
		} else {
			args = append([]string{"-c", "core.longpaths=true"}, args...)
		}
	}
	args = append([]string{"-c", "commit.gpgsign=false"}, args...)
	logging.Debugf("git %v (dir=%s)\n", args, dir)
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	return cmd
}

// runGit runs a git command in the given working directory.
func runGit(ctx context.Context, dir string, args ...string) error {
	cmd := gitCommand(ctx, dir, args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		logging.Debugf("git %v failed: %v\n%s", args, err, out.String())
		return fmt.Errorf("git %v: %w\n%s", args, err, out.String())
	}
	return nil
}

// runGitOutput runs a git command and returns its combined stdout+stderr.
func runGitOutput(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := gitCommand(ctx, dir, args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		logging.Debugf("git %v failed: %v\n%s", args, err, out.String())
		return "", fmt.Errorf("git %v: %w\n%s", args, err, out.String())
	}
	return out.String(), nil
}

// logStagedDiff logs a stat summary of staged changes to the debug log.
func logStagedDiff(ctx context.Context, dir string) {
	stat, err := runGitOutput(ctx, dir, "diff", "--cached", "--stat")
	if err != nil || stat == "" {
		return
	}
	logging.Infof("staged diff:\n%s", stat)
}
