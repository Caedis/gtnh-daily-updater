package updater

import (
	"errors"
	"testing"

	"github.com/caedis/gtnh-daily-updater/internal/downloader"
)

func TestLiveLine(t *testing.T) {
	gt5 := downloader.ActiveFile{Filename: "GT5-Unofficial.jar", Downloaded: 12_100_000, Size: 48_000_000}
	unknown := downloader.ActiveFile{Filename: "a.jar", Downloaded: 500, Size: -1}
	cases := []struct {
		name  string
		p     downloader.Progress
		width int
		want  string
	}{
		{"full", downloader.Progress{Completed: 8, Total: 12, Speed: 3.4e6, Active: []downloader.ActiveFile{gt5, unknown, unknown}}, 79,
			"  [8/12] 3.4 MB/s | GT5-Unofficial.jar 12.1/48.0 MB (+2 more)"},
		{"unknown size and failure", downloader.Progress{Completed: 1, Failed: 1, Total: 3, Active: []downloader.ActiveFile{unknown}}, 79,
			"  [1/3] 1 failed 0.0 KB/s | a.jar 0.5 KB"},
		{"short filename", downloader.Progress{Completed: 8, Total: 12, Speed: 3.4e6, Active: []downloader.ActiveFile{gt5}}, 45,
			"  [8/12] 3.4 MB/s | GT5-Unoff... 12.1/48.0 MB"},
		{"tiny terminal", downloader.Progress{Completed: 8, Total: 12, Speed: 3.4e6, Active: []downloader.ActiveFile{gt5}}, 12,
			"  [8/12] ..."},
	}
	for _, c := range cases {
		if got := liveLine(c.p, c.width); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}

func TestFinishedLine(t *testing.T) {
	cases := []struct {
		file downloader.FinishedFile
		want string
	}{
		{downloader.FinishedFile{Filename: "a.jar", Size: 2_500_000}, "  [3/5] a.jar (2.5 MB)"},
		{downloader.FinishedFile{Filename: "a.jar", Cached: true}, "  [3/5] a.jar (cached)"},
		{downloader.FinishedFile{Filename: "a.jar", Err: errors.New("HTTP 500")}, "  [3/5] FAILED a.jar: HTTP 500"},
	}
	for _, c := range cases {
		if got := finishedLine(downloader.Progress{Completed: 2, Failed: 1, Total: 5, Finished: &c.file}); got != c.want {
			t.Errorf("got %q want %q", got, c.want)
		}
	}
}
