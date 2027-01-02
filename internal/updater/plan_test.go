package updater

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/caedis/gtnh-daily-updater/internal/config"
	"github.com/caedis/gtnh-daily-updater/internal/logging"
)

// planFixture is an applyFixture instance of TestMod holding the given files in mods/.
func planFixture(t *testing.T, files ...string) string {
	t.Helper()
	failOn := ""
	instanceDir := applyFixture(t, "TestMod", &failOn)
	for _, name := range files {
		path := filepath.Join(instanceDir, "mods", filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, path, "old")
	}
	return instanceDir
}

func editState(t *testing.T, instanceDir string, edit func(*config.LocalState)) {
	t.Helper()
	state, err := config.Load(instanceDir)
	if err != nil {
		t.Fatal(err)
	}
	edit(state)
	if err := state.Save(instanceDir); err != nil {
		t.Fatal(err)
	}
}

// logged returns what fn logs.
func logged(t *testing.T, fn func() error) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "out.log")
	if err := logging.SetOutputFile(path); err != nil {
		t.Fatal(err)
	}
	err := fn()
	_ = logging.SetOutputFile("")
	if err != nil {
		t.Fatal(err)
	}
	out, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func statusOutput(t *testing.T, instanceDir string) string {
	t.Helper()
	return logged(t, func() error { return Status(t.Context(), instanceDir, "", "") })
}

func TestStatusAgreesWithUpdate(t *testing.T) {
	const upToDate = "Already up to date."
	for _, tt := range []struct {
		name  string
		files []string
		edit  func(*config.LocalState)
		want  string
	}{
		{"exclude in other casing", nil, func(s *config.LocalState) { s.ExcludeMods = []string{"testmod"} }, upToDate},
		{"new build without changes", []string{"TestMod-2.0.0.jar"}, func(s *config.LocalState) { s.DisplayVersion = "older" }, upToDate},
		{"jar deleted since the last update", nil, func(s *config.LocalState) {
			s.ManifestDate = "2026-02-20"
			s.Mods = map[string]config.InstalledMod{"TestMod": {Version: "2.0.0", Filename: "TestMod-2.0.0.jar"}}
		}, "1 added, 0 removed, 0 updated, 0 unchanged"},
		{"outdated", []string{"TestMod-1.0.0.jar"}, nil, "0 added, 0 removed, 1 updated, 0 unchanged"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			instanceDir := planFixture(t, tt.files...)
			if tt.edit != nil {
				editState(t, instanceDir, tt.edit)
			}
			before, err := os.ReadFile(filepath.Join(instanceDir, config.StateFile))
			if err != nil {
				t.Fatal(err)
			}
			if out := statusOutput(t, instanceDir); !strings.Contains(out, tt.want) {
				t.Errorf("status output misses %q:\n%s", tt.want, out)
			}
			wantFile(t, filepath.Join(instanceDir, config.StateFile), string(before))

			result, err := Run(t.Context(), Options{InstanceDir: instanceDir, NoCache: true})
			if err != nil {
				t.Fatal(err)
			}
			if result.UpToDate != (tt.want == upToDate) {
				t.Errorf("update UpToDate = %v, disagrees with status", result.UpToDate)
			}
		})
	}
}

func TestStatusReportsMissingLauncherLibrary(t *testing.T) {
	failOn := ""
	instanceDir := applyFixture(t, "lwjgl3ify", &failOn)
	writeTestFile(t, filepath.Join(instanceDir, "mods", "lwjgl3ify-2.0.0.jar"), "current")
	out := statusOutput(t, instanceDir)
	if !strings.Contains(out, "launcher library → 2.0.0") || strings.Contains(out, "Already up to date") {
		t.Errorf("status does not report the missing library:\n%s", out)
	}
}

func TestRun_ReplacesJarInVersionFolder(t *testing.T) {
	instanceDir := planFixture(t, "1.7.10/TestMod-1.0.0.jar")
	if _, err := Run(t.Context(), Options{InstanceDir: instanceDir, NoCache: true}); err != nil {
		t.Fatal(err)
	}
	mods := filepath.Join(instanceDir, "mods")
	wantFile(t, filepath.Join(mods, "TestMod-2.0.0.jar"), "new")
	if _, err := os.Stat(filepath.Join(mods, "1.7.10", "TestMod-1.0.0.jar")); !os.IsNotExist(err) {
		t.Errorf("old jar is still in the version folder: %v", err)
	}
}

func TestRun_KeepsCurrentJarInVersionFolder(t *testing.T) {
	instanceDir := planFixture(t, "1.7.10/TestMod-2.0.0.jar")
	result, err := Run(t.Context(), Options{InstanceDir: instanceDir, NoCache: true, Force: true})
	if err != nil {
		t.Fatal(err)
	}
	if result.Unchanged != 1 {
		t.Errorf("result = %+v, want the mod unchanged", result)
	}
	wantFile(t, filepath.Join(instanceDir, "mods", "1.7.10", "TestMod-2.0.0.jar"), "old")
}

func TestRun_IgnoresJarsForgeDoesNotLoad(t *testing.T) {
	instanceDir := planFixture(t, "backup/TestMod-2.0.0.jar")
	if _, err := Run(t.Context(), Options{InstanceDir: instanceDir, NoCache: true}); err != nil {
		t.Fatal(err)
	}
	mods := filepath.Join(instanceDir, "mods")
	wantFile(t, filepath.Join(mods, "TestMod-2.0.0.jar"), "new")
	wantFile(t, filepath.Join(mods, "backup", "TestMod-2.0.0.jar"), "old")
}

func TestDuplicateJarsWarn(t *testing.T) {
	for _, tt := range []struct {
		name  string
		files []string
		warn  bool
	}{
		{"two versions", []string{"1.7.10/TestMod-1.0.0.jar", "TestMod-2.0.0.jar"}, true},
		{"old one disabled", []string{"TestMod-1.0.0.jar.disabled", "TestMod-2.0.0.jar"}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			instanceDir := planFixture(t, tt.files...)
			outputs := map[string]string{
				"status": statusOutput(t, instanceDir),
				"update": logged(t, func() error {
					_, err := Run(t.Context(), Options{InstanceDir: instanceDir, NoCache: true})
					return err
				}),
			}
			for command, out := range outputs {
				// Either way the current jar is the one tracked.
				if !strings.Contains(out, "Already up to date.") {
					t.Errorf("%s is not up to date:\n%s", command, out)
				}
				got := strings.Contains(out, "TestMod is installed twice, remove one of: "+tt.files[1]+", "+tt.files[0])
				if got != tt.warn {
					t.Errorf("%s warned = %v, want %v:\n%s", command, got, tt.warn, out)
				}
			}
			for _, name := range tt.files {
				wantFile(t, filepath.Join(instanceDir, "mods", filepath.FromSlash(name)), "old")
			}
		})
	}
}

func TestInitAppliesExcludeInOtherCasing(t *testing.T) {
	instanceDir := planFixture(t, "TestMod-1.0.0.jar", "user.jar")
	editState(t, instanceDir, func(s *config.LocalState) { s.ExcludeMods = []string{"testmod"} })
	t.Setenv("PATH", t.TempDir()) // without git, init skips cloning the config repo

	out := logged(t, func() error { return Init(t.Context(), instanceDir, "server", "cfg-1", "daily", "") })
	if !strings.Contains(out, "- user.jar") {
		t.Errorf("unrecognized jar not listed:\n%s", out)
	}
	state, err := config.Load(instanceDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Mods) != 0 {
		t.Errorf("excluded mod is tracked: %+v", state.Mods)
	}
	if _, err := os.Stat(filepath.Join(instanceDir, "mods", "TestMod-1.0.0.jar")); !os.IsNotExist(err) {
		t.Errorf("excluded jar was not removed: %v", err)
	}
}
