package updater

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/caedis/gtnh-daily-updater/internal/diff"
	"github.com/caedis/gtnh-daily-updater/internal/logging"
)

// Status shows what an update would change. It writes nothing to the instance.
func Status(ctx context.Context, instanceDir, githubToken, curseforgeKey string) error {
	state, err := loadAndLogState(instanceDir)
	if err != nil {
		return err
	}
	// Printed before the lookups, so a failed one still leaves the user with something.
	logging.Infof("Side:      %s\n", state.Side)
	logging.Infof("Mode:      %s\n", resolveMode(state))
	logging.Infof("Current:   %s\n", installedVersion(state))

	plan, err := planUpdate(ctx, state, Options{InstanceDir: instanceDir, GithubToken: githubToken, CurseForgeKey: curseforgeKey})
	if err != nil {
		return err
	}
	logging.Infof("Latest:    %s\n", plan.displayVersion.Long)
	if plan.upToDate() {
		logging.Infoln("\nAlready up to date.")
		return nil
	}

	added, removed, updated, unchanged := diff.Summary(plan.changes)
	logging.Infof("\nChanges available:\n")
	logging.Infof("  %d added, %d removed, %d updated, %d unchanged\n", added, removed, updated, unchanged)
	if plan.updateLibrary {
		logging.Infof("  lwjgl3ify launcher library → %s\n", plan.libraryVersion)
	}
	if plan.oldConfigVersion != plan.configVersion {
		logging.Infof("  Config: %s → %s\n", plan.oldConfigVersion, plan.configVersion)
	}
	if len(state.ExcludeMods) > 0 {
		logging.Infof("  Excluding: %s\n", strings.Join(state.ExcludeMods, ", "))
	}
	if len(state.ExtraMods) > 0 {
		logging.Infof("  Extra mods: %s\n", strings.Join(slices.Sorted(maps.Keys(state.ExtraMods)), ", "))
	}
	return nil
}
