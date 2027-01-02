package versionstamp

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// BuildID identifies a dev build of the pack.
type BuildID struct {
	Mode   string // "daily" or "experimental"
	Count  int
	Date   string // "2026-07-28"
	Beyond bool   // stamped by a --latest run, see Build
}

func (b BuildID) String() string {
	plus := ""
	if b.Beyond {
		plus = "+"
	}
	return fmt.Sprintf("%s %d%s (%s)", b.Mode, b.Count, plus, b.Date)
}

var stampPattern = regexp.MustCompile(`\((Daily|Experimental) (\d+)(\+?)\) (?:- |\()(\d{4}-\d{2}-\d{2})\)?$`)

// Parse reads a build out of a stamped version string.
func Parse(s string) (BuildID, bool) {
	m := stampPattern.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return BuildID{}, false
	}
	count, err := strconv.Atoi(m[2])
	if err != nil {
		return BuildID{}, false
	}
	return BuildID{Mode: strings.ToLower(m[1]), Count: count, Date: m[4], Beyond: m[3] != ""}, true
}

// Detect reads the installed build from the stamped pack files. ok is false
// when no file names a dev build. Files naming different builds are an error.
func Detect(gameDir string) (build BuildID, ok bool, err error) {
	foundIn := ""
	for _, src := range []struct{ path, key string }{
		{mainMenuPath, ""},
		{dreamcraftPath, dreamcraftKey},
		{coreModPath, coreModKey},
	} {
		content, err := os.ReadFile(filepath.Join(gameDir, filepath.FromSlash(src.path)))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return BuildID{}, false, err
		}
		_, value := parseLines(string(content)).findKey(src.key)
		b, parsed := Parse(value)
		if !parsed {
			continue
		}
		if ok && b != build {
			return BuildID{}, false, fmt.Errorf("%s says %s but %s says %s", foundIn, build, src.path, b)
		}
		build, ok, foundIn = b, true, src.path
	}
	return build, ok, nil
}
