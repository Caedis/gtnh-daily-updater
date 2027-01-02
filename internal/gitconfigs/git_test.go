package gitconfigs

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestCommitsIgnoreGlobalSigning(t *testing.T) {
	global := filepath.Join(t.TempDir(), "gitconfig")
	// Signing fails with this program, so a signed commit would too.
	content := "[user]\n\tname = t\n\temail = t@localhost\n[commit]\n\tgpgsign = true\n[gpg]\n\tprogram = gtnh-no-such-gpg\n"
	if err := os.WriteFile(global, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", global)

	dir := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q"},
		{"commit", "--allow-empty", "-m", "first"},
	} {
		if err := runGit(context.Background(), dir, args...); err != nil {
			t.Fatal(err)
		}
	}
}
