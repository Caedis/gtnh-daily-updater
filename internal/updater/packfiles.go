package updater

import (
	"context"
	"fmt"
	"os"

	"github.com/caedis/gtnh-daily-updater/internal/config"
)

// refreshPackFiles updates the pack files that come from neither the mods nor
// the config repo. Failures are logged and returned as warnings, as the update
// itself has succeeded by then.
func refreshPackFiles(ctx context.Context, opts Options, gameDir string, plan *updatePlan, state *config.LocalState) []error {
	var warnings []error
	warn := func(err error) {
		if err != nil {
			warnings = append(warnings, err)
		}
	}
	warn(refreshDefaultQuests(ctx, opts, gameDir, state))
	warn(refreshDefaultGuide(ctx, opts, gameDir, state, plan.configVersion))
	warnings = append(warnings, refreshResourcePacks(ctx, opts, gameDir, state.Side, plan.configVersion)...)
	if err := refreshDailyTranslation(ctx, opts, gameDir, plan.mode, state, plan.db); err != nil {
		warn(fmt.Errorf("Translation: %w", err))
	}
	return warnings
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
