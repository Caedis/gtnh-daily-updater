package profile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/caedis/gtnh-daily-updater/internal/logging"
)

func TestLoadWarnsAboutUnknownSettings(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := Save("typo", &Profile{}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(Dir(), "typo.toml"), []byte("latest = true\nresource-pack = true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "log")
	if err := logging.SetOutputFile(log); err != nil {
		t.Fatal(err)
	}
	p, err := Load("typo")
	_ = logging.Close()
	if err != nil || p.Latest == nil || !*p.Latest {
		t.Fatalf("Load = %+v, %v", p, err)
	}
	out, err := os.ReadFile(log)
	if err != nil || !strings.Contains(string(out), "resource-pack") || !strings.Contains(string(out), "typo.toml") || strings.Contains(string(out), "latest") {
		t.Errorf("warning = %q, %v", out, err)
	}
}
