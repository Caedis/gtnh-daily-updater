package updater

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/caedis/gtnh-daily-updater/internal/config"
	"github.com/caedis/gtnh-daily-updater/internal/fileutil"
	"github.com/caedis/gtnh-daily-updater/internal/gitconfigs"
	"github.com/caedis/gtnh-daily-updater/internal/logging"
)

var packReleaseURL = gitconfigs.RemoteURL + "/releases/download"

// refreshDefaultQuests installs the packed quests of the installed config version.
// The release build generates them, so the config repo never has them.
func refreshDefaultQuests(ctx context.Context, opts Options, gameDir string, state *config.LocalState) error {
	version := state.ConfigVersion
	dest := filepath.Join(gameDir, filepath.FromSlash(gitconfigs.DefaultQuestsArchivePath))
	if version == "" || !opts.Force && state.DefaultQuestsVersion == version && fileExists(dest) {
		return nil
	}

	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	data, err := fetchDefaultQuests(ctx, version)
	if err == nil && data != nil {
		if err = os.MkdirAll(filepath.Dir(dest), 0755); err == nil {
			err = fileutil.WriteFileAtomic(dest, data, 0644)
		}
	}
	if err == nil {
		state.DefaultQuestsVersion = version
		err = state.Save(opts.InstanceDir)
	}
	if err != nil {
		err = fmt.Errorf("DefaultQuests.json.gz (%s): update failed: %w", version, err)
		logging.Infof("  Warning: %v\n", err)
		return err
	}
	if data == nil {
		logging.Debugf("Verbose: release %s has no packed quests\n", version)
	} else {
		logging.Infof("  DefaultQuests.json.gz (%s): updated\n", version)
	}
	return nil
}

// fetchDefaultQuests reads the packed quests out of a release ZIP.
// It returns nil data for releases that predate them.
func fetchDefaultQuests(ctx context.Context, version string) ([]byte, error) {
	release, err := openRemoteZIP(ctx, packReleaseURL+"/"+version+"/"+version+".zip")
	if err != nil {
		return nil, err
	}
	for _, entry := range release.File {
		if entry.Name != gitconfigs.DefaultQuestsArchivePath {
			continue
		}
		const maxQuestBytes = 64 << 20
		if entry.UncompressedSize64 > maxQuestBytes {
			return nil, fmt.Errorf("packed quests exceed %d MiB", maxQuestBytes>>20)
		}
		file, err := entry.Open()
		if err != nil {
			return nil, err
		}
		defer file.Close()
		data, err := io.ReadAll(file)
		if err != nil {
			return nil, fmt.Errorf("reading packed quests: %w", err)
		}
		// Reading to the end verifies the gzip checksum.
		gz, err := gzip.NewReader(bytes.NewReader(data))
		if err == nil {
			_, err = io.Copy(io.Discard, gz)
		}
		if err != nil {
			return nil, fmt.Errorf("invalid packed quests: %w", err)
		}
		return data, nil
	}
	return nil, nil
}

const rangeBlockSize = 1 << 20

// openRemoteZIP reads a ZIP over HTTP, downloading only the needed parts.
func openRemoteZIP(ctx context.Context, url string) (*zip.Reader, error) {
	remote := &rangeReader{ctx: ctx, url: url, blocks: map[int64][]byte{}}
	if _, err := remote.block(0); err != nil {
		return nil, err
	}
	archive, err := zip.NewReader(remote, remote.size)
	if err != nil {
		return nil, fmt.Errorf("reading release ZIP: %w", err)
	}
	return archive, nil
}

// rangeReader reads a remote file in cached blocks, as the release ZIP is about 200 MB.
// It is not safe for concurrent use.
type rangeReader struct {
	ctx    context.Context
	url    string
	size   int64 // set by the first block
	blocks map[int64][]byte
}

func (r *rangeReader) ReadAt(p []byte, off int64) (int, error) {
	n := 0
	for n < len(p) {
		if off >= r.size {
			return n, io.EOF
		}
		block, err := r.block(off / rangeBlockSize)
		if err != nil {
			return n, err
		}
		copied := copy(p[n:], block[off%rangeBlockSize:])
		n += copied
		off += int64(copied)
	}
	return n, nil
}

func (r *rangeReader) block(index int64) ([]byte, error) {
	if block, ok := r.blocks[index]; ok {
		return block, nil
	}
	req, err := http.NewRequestWithContext(r.ctx, http.MethodGet, r.url, nil)
	if err != nil {
		return nil, err
	}
	start := index * rangeBlockSize
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, start+rangeBlockSize-1))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent {
		return nil, fmt.Errorf("downloading release ZIP: HTTP %d, want 206", resp.StatusCode)
	}
	_, total, _ := strings.Cut(resp.Header.Get("Content-Range"), "/")
	size, err := strconv.ParseInt(total, 10, 64)
	if err != nil || r.size != 0 && size != r.size {
		return nil, fmt.Errorf("unexpected Content-Range %q", resp.Header.Get("Content-Range"))
	}
	block := make([]byte, max(0, min(rangeBlockSize, size-start)))
	if _, err := io.ReadFull(resp.Body, block); err != nil {
		return nil, fmt.Errorf("downloading release ZIP: %w", err)
	}
	r.size = size
	r.blocks[index] = block
	return block, nil
}
