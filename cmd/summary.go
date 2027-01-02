package cmd

import (
	"github.com/caedis/gtnh-daily-updater/internal/logging"
	"github.com/caedis/gtnh-daily-updater/internal/updater"
)

// printResult reports a finished update.
func printResult(r *updater.UpdateResult, dryRun bool) {
	if !r.UpToDate && !dryRun {
		logging.Infof("\nUpdate complete: %s\n", versionTransition(r.OldVersion, r.NewVersion))
		logging.Infof("  Mods: %d added, %d removed, %d updated, %d unchanged\n", r.Added, r.Removed, r.Updated, r.Unchanged)
		if r.ConfigUpdated {
			logging.Infof("  Pack configs: %s → %s\n", r.OldConfigVersion, r.NewConfigVersion)
		}
	}
	// An up-to-date run still repairs a stale version stamp.
	if len(r.StampedFiles) > 0 {
		logging.Infof("  Version stamped into %d file(s)\n", len(r.StampedFiles))
	}
}

// versionTransition renders the headline form: an arrow when the pack version
// moved, otherwise the current version with a note.
func versionTransition(old, new string) string {
	if old == new {
		return new + " (pack version unchanged)"
	}
	return old + " → " + new
}

// versionCell renders the table form: an arrow when the pack version moved,
// otherwise just the version. No prose — it sits in a column.
func versionCell(old, new string) string {
	if old == new {
		return new
	}
	return old + " → " + new
}
