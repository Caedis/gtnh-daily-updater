package profile

import (
	"testing"

	"github.com/spf13/pflag"
)

func testFlags() (fs *pflag.FlagSet, latest *bool, concurrency *int, cacheDir *string) {
	fs = pflag.NewFlagSet("", pflag.ContinueOnError)
	return fs, fs.Bool("latest", false, ""), fs.Int("concurrency", 6, ""), fs.String("cache-dir", "", "")
}

func TestApply(t *testing.T) {
	yes, three, dir, side := true, 3, "profile", "client"
	p := &Profile{Latest: &yes, Concurrency: &three, CacheDir: &dir, Side: &side} // there is no side flag
	fs, latest, concurrency, cacheDir := testFlags()
	if err := fs.Parse([]string{"--cache-dir", "flag"}); err != nil {
		t.Fatal(err)
	}
	if err := p.Apply(fs); err != nil {
		t.Fatal(err)
	}
	if !*latest || *concurrency != 3 || *cacheDir != "flag" {
		t.Errorf("latest=%v concurrency=%d cache-dir=%q", *latest, *concurrency, *cacheDir)
	}
	if fs.Changed("latest") {
		t.Error("profile values must not count as given flags")
	}
}

func TestFromFlags(t *testing.T) {
	fs, _, _, _ := testFlags()
	if err := fs.Parse([]string{"--latest=false", "--concurrency", "2"}); err != nil {
		t.Fatal(err)
	}
	p := FromFlags(fs)
	if p.Latest == nil || *p.Latest || p.Concurrency == nil || *p.Concurrency != 2 || p.CacheDir != nil {
		t.Errorf("profile = %+v", p)
	}
}
