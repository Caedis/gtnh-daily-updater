package updater

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/caedis/gtnh-daily-updater/internal/config"
)

// extraFixture is an up-to-date instance with one extra mod added.
func extraFixture(t *testing.T, spec config.ExtraModSpec) string {
	t.Helper()
	instanceDir := planFixture(t, "TestMod-2.0.0.jar")
	editState(t, instanceDir, func(s *config.LocalState) { s.ExtraMods = map[string]config.ExtraModSpec{"Extra": spec} })
	return instanceDir
}

func TestRun_DirectURLWithQueryInstallsOnce(t *testing.T) {
	instanceDir := extraFixture(t, config.ExtraModSpec{Source: "https://example.test/extra-1.0.jar?token=1"})
	opts := Options{InstanceDir: instanceDir, NoCache: true}
	if _, err := Run(t.Context(), opts); err != nil {
		t.Fatal(err)
	}
	wantFile(t, filepath.Join(instanceDir, "mods", "extra-1.0.jar"), "new")
	if result, err := Run(t.Context(), opts); err != nil || !result.UpToDate {
		t.Errorf("second run = %+v, %v; want up to date", result, err)
	}
}

func TestRun_KeepsInstalledExtraWhenLookupFails(t *testing.T) {
	// Needs a CurseForge key, so the lookup fails.
	spec := config.ExtraModSpec{Source: "curseforge:12"}
	t.Run("installed", func(t *testing.T) {
		instanceDir := extraFixture(t, spec)
		jar := filepath.Join(instanceDir, "mods", "extra.jar")
		writeTestFile(t, jar, "old")
		editState(t, instanceDir, func(s *config.LocalState) {
			s.Mods = map[string]config.InstalledMod{"Extra": {Version: "7", Filename: "extra.jar", Side: "BOTH"}}
		})
		out := logged(t, func() error {
			result, err := Run(t.Context(), Options{InstanceDir: instanceDir, NoCache: true})
			if err == nil && !result.UpToDate {
				t.Errorf("result = %+v, want up to date", result)
			}
			return err
		})
		if !strings.Contains(out, "Warning: extra mod Extra stays at 7") {
			t.Errorf("no warning:\n%s", out)
		}
		wantFile(t, jar, "old")
	})
	t.Run("not installed", func(t *testing.T) {
		instanceDir := extraFixture(t, spec)
		if _, err := Run(t.Context(), Options{InstanceDir: instanceDir, NoCache: true}); err == nil || !strings.Contains(err.Error(), "Extra") {
			t.Errorf("err = %v, want the extra named", err)
		}
	})
}
