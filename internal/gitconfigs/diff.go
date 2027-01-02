package gitconfigs

import (
	"bytes"
	"context"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// Diff returns the instance's changes to the configs of pack version, as of the
// last snapshot. file limits it to one file or folder: a tracked path, or a path
// inside config/. Without full, a diff of everything is only a summary.
func Diff(ctx context.Context, gameDir, version, file string, full bool) (string, error) {
	args := []string{"diff", version + ".." + LocalBranch}
	if file != "" {
		args = append(args, "--", trackedPath(file))
	} else if !full {
		args = append(args, "--stat")
	}
	cmd := gitCommand(ctx, ConfigRepoDir(gameDir), args...)
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git diff: %w\n%s", err, stderr.String())
	}
	return out.String(), nil
}

// trackedPath resolves a path given by the user to one inside the repo.
func trackedPath(file string) string {
	file = filepath.ToSlash(file)
	tracked := slices.ContainsFunc(allTrackedItems, func(item trackedItem) bool {
		return file == item.Name || strings.HasPrefix(file, item.Name+"/")
	})
	if tracked || filepath.IsAbs(file) {
		return file
	}
	return path.Join("config", file)
}
