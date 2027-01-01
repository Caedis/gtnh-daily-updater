package downloader

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A truncated first attempt must not add to the second attempt's count.
func TestRun_ProgressResetsOnRetry(t *testing.T) {
	const size = 1000
	seen := make(chan struct{})
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		w.Header().Set("Content-Length", "1000")
		w.Write([]byte(strings.Repeat("x", 600)))
		if n == 1 {
			return
		}
		w.(http.Flusher).Flush()
		// Hold the body open until a snapshot shows the partial file.
		select {
		case <-seen:
		case <-time.After(5 * time.Second):
		}
		w.Write([]byte(strings.Repeat("x", 400)))
	}))
	defer srv.Close()

	dls := []Download{{URL: srv.URL, Filename: "a.jar", ModName: "a"}}
	cacheDir := t.TempDir()
	var finished []FinishedFile
	signaled, sawSpeed := false, false
	results := Run(context.Background(), dls, t.TempDir(), 1, "", cacheDir, func(p Progress) {
		if p.Finished != nil {
			finished = append(finished, *p.Finished)
			return
		}
		sawSpeed = sawSpeed || p.Speed > 0
		for _, f := range p.Active {
			if f.Downloaded > size {
				t.Errorf("downloaded %d exceeds size", f.Downloaded)
			}
			if attempts.Load() == 2 && f.Downloaded == 600 && f.Size == size && !signaled {
				signaled = true
				close(seen)
			}
		}
	})
	if results[0].Err != nil {
		t.Fatal(results[0].Err)
	}
	if !signaled || !sawSpeed {
		t.Errorf("partial snapshot seen=%v speed seen=%v", signaled, sawSpeed)
	}
	if len(finished) != 1 || finished[0].Size != size || finished[0].Cached {
		t.Errorf("finished = %+v", finished)
	}

	// Second run hits the cache.
	Run(context.Background(), dls, t.TempDir(), 1, "", cacheDir, func(p Progress) {
		if p.Speed != 0 {
			t.Errorf("cache hit counted as network speed %f", p.Speed)
		}
		if p.Finished != nil && (!p.Finished.Cached || p.Completed != 1) {
			t.Errorf("cache hit: %+v", p)
		}
	})
}

func TestRun_ProgressCountsFailures(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var last Progress
	Run(ctx, []Download{{URL: srv.URL, Filename: "a.jar", ModName: "a"}}, t.TempDir(), 1, "", "", func(p Progress) { last = p })
	if last.Completed != 0 || last.Failed != 1 || last.Finished == nil || last.Finished.Err == nil {
		t.Errorf("last = %+v", last)
	}
}
