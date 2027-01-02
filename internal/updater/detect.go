package updater

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/caedis/gtnh-daily-updater/internal/config"
	"github.com/caedis/gtnh-daily-updater/internal/github"
	"github.com/caedis/gtnh-daily-updater/internal/logging"
	"github.com/caedis/gtnh-daily-updater/internal/manifest"
	"github.com/caedis/gtnh-daily-updater/internal/versionstamp"
)

var (
	dailyBuildsURL     = "https://github.com/GTNewHorizons/GTNH-Daily-Builds/releases/download"
	manifestCommitsURL = "https://api.github.com/repos/GTNewHorizons/DreamAssemblerXXL/commits"
	manifestRawURL     = "https://raw.githubusercontent.com/GTNewHorizons/DreamAssemblerXXL"
)

// commitBuildPattern matches "Accept daily 2027-01-02+933" and
// "Upload daily changelog from daily 924 to 925".
var commitBuildPattern = regexp.MustCompile(`^(?:Accept|Upload) .*(?:\+| to )(\d+)$`)

// detectConfigVersion works out which config version and mode an instance is on.
// state may be nil.
func detectConfigVersion(ctx context.Context, gameDir string, state *config.LocalState, token string) (configVersion, mode string, err error) {
	build, ok, err := versionstamp.Detect(gameDir)
	if err != nil {
		return "", "", err
	}
	if state != nil && state.ConfigVersion != "" {
		// Stamps can lag behind the state (--no-version-stamp), but a newer stamp
		// means the instance was replaced since.
		known, parsed := versionstamp.Parse(state.DisplayVersion)
		if !ok || parsed && known.Mode == build.Mode && known.Count >= build.Count {
			return state.ConfigVersion, resolveMode(state), nil
		}
	}
	if !ok {
		return "", "", errors.New("no daily or experimental version found in the instance's config files")
	}
	logging.Infof("Detected build: %s\n", build)
	if build.Beyond {
		return "", "", fmt.Errorf("%s was updated with --latest, so its configs may be newer than the build", build)
	}
	configVersion, err = configVersionForBuild(ctx, build, token)
	if err != nil {
		return "", "", fmt.Errorf("looking up config version of %s: %w", build, err)
	}
	return configVersion, build.Mode, nil
}

// configVersionForBuild reads the manifest the build was assembled from.
func configVersionForBuild(ctx context.Context, build versionstamp.BuildID, token string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()

	var releaseErr error
	if build.Mode == manifest.ModeDaily {
		var version string
		if version, releaseErr = configVersionFromRelease(ctx, build); releaseErr == nil {
			return version, nil
		}
		logging.Debugf("Verbose: no release manifest for %s (%v), trying the manifest history\n", build, releaseErr)
	}
	// Old daily releases get deleted and experimentals have none.
	version, err := configVersionFromHistory(ctx, build, token)
	if err != nil {
		return "", errors.Join(releaseErr, err)
	}
	return version, nil
}

func configVersionFromRelease(ctx context.Context, build versionstamp.BuildID) (string, error) {
	tag := fmt.Sprintf("daily-%s+%d", build.Date, build.Count)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dailyBuildsURL+"/"+tag+"/gtnh-"+tag+"-manifest.json.zip", nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("release %s: HTTP %d", tag, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return "", err
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("release %s manifest: %w", tag, err)
	}
	file, err := archive.Open("daily.json")
	if err != nil {
		return "", fmt.Errorf("release %s manifest: %w", tag, err)
	}
	defer file.Close()
	var m manifest.DailyManifest
	if err := json.NewDecoder(io.LimitReader(file, 64<<20)).Decode(&m); err != nil {
		return "", fmt.Errorf("release %s manifest: %w", tag, err)
	}
	if m.Config == "" {
		return "", fmt.Errorf("release %s manifest has no config version", tag)
	}
	return m.Config, nil
}

// configVersionFromHistory finds the commit that published the build's manifest.
func configVersionFromHistory(ctx context.Context, build versionstamp.BuildID, token string) (string, error) {
	day, err := time.Parse(time.DateOnly, build.Date)
	if err != nil {
		return "", err
	}
	path := "releases/manifests/" + build.Mode + ".json"
	var commits []struct {
		SHA    string `json:"sha"`
		Commit struct {
			Message string `json:"message"`
		} `json:"commit"`
	}
	url := fmt.Sprintf("%s?path=%s&per_page=100&since=%s&until=%s", manifestCommitsURL, path,
		day.Format(time.RFC3339), day.AddDate(0, 0, 3).Format(time.RFC3339))
	if err := github.FetchJSONPreferToken(ctx, url, token, &commits); err != nil {
		return "", fmt.Errorf("fetching manifest history: %w", err)
	}
	for _, c := range commits {
		subject, _, _ := strings.Cut(c.Commit.Message, "\n")
		m := commitBuildPattern.FindStringSubmatch(subject)
		if m == nil || m[1] != strconv.Itoa(build.Count) {
			continue
		}
		var old manifest.DailyManifest
		if err := github.FetchJSON(ctx, manifestRawURL+"/"+c.SHA+"/"+path, "", &old); err != nil {
			return "", fmt.Errorf("fetching manifest at %s: %w", c.SHA, err)
		}
		if old.Config == "" {
			return "", fmt.Errorf("manifest at %s has no config version", c.SHA)
		}
		return old.Config, nil
	}
	return "", errors.New("build not found in the manifest history")
}
