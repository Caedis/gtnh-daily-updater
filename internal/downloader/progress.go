package downloader

import (
	"io"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

const (
	progressInterval = 250 * time.Millisecond
	// speedSamples is how many ticks the speed is averaged over (2s).
	speedSamples = 8
)

// Progress is a snapshot of a running batch.
type Progress struct {
	Completed int64 // files downloaded or copied from cache
	Failed    int64
	Total     int64
	// Active lists files in flight, longest-running first.
	Active []ActiveFile
	// Speed is the recent network rate in bytes per second.
	Speed float64
	// Finished is set when a file has just finished, nil on periodic snapshots.
	Finished *FinishedFile
}

type ActiveFile struct {
	Filename   string
	Downloaded int64
	Size       int64 // -1 when unknown
}

type FinishedFile struct {
	Filename string
	Size     int64 // bytes received, 0 when cached
	Cached   bool
	Err      error
}

// fileProgress counts the bytes of one file's current attempt.
type fileProgress struct {
	filename   string
	downloaded atomic.Int64
	size       atomic.Int64
	fetched    atomic.Bool
	received   *atomic.Int64 // batch-wide network bytes, never reset
}

// reset discards the counts of a previous attempt.
func (f *fileProgress) reset() {
	f.downloaded.Store(0)
	f.size.Store(-1)
}

// track counts bytes read from body.
func (f *fileProgress) track(body io.Reader, size int64) io.Reader {
	f.size.Store(size)
	f.fetched.Store(true)
	return &countingReader{r: body, file: f}
}

type countingReader struct {
	r    io.Reader
	file *fileProgress
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.file.downloaded.Add(int64(n))
	c.file.received.Add(int64(n))
	return n, err
}

type speedSample struct {
	at    time.Time
	bytes int64
}

// tracker follows a batch and serializes onProgress calls.
type tracker struct {
	onProgress func(Progress)
	received   atomic.Int64

	mu        sync.Mutex
	total     int64
	completed int64
	failed    int64
	active    []*fileProgress // in start order
	samples   []speedSample
	speed     float64
}

// run emits periodic snapshots until the returned stop function is called.
// No snapshot is emitted after stop returns.
func (t *tracker) run() (stop func()) {
	if t.onProgress == nil {
		return func() {}
	}
	done := make(chan struct{})
	stopped := make(chan struct{})
	t.samples = []speedSample{{at: time.Now()}}
	go func() {
		defer close(stopped)
		ticker := time.NewTicker(progressInterval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case now := <-ticker.C:
				t.mu.Lock()
				t.sample(now)
				t.emit(nil)
				t.mu.Unlock()
			}
		}
	}()
	return func() {
		close(done)
		<-stopped
	}
}

// sample updates the speed. Callers hold mu.
func (t *tracker) sample(now time.Time) {
	t.samples = append(t.samples, speedSample{now, t.received.Load()})
	if len(t.samples) > speedSamples+1 {
		t.samples = t.samples[1:]
	}
	first, last := t.samples[0], t.samples[len(t.samples)-1]
	if elapsed := last.at.Sub(first.at).Seconds(); elapsed > 0 {
		t.speed = float64(last.bytes-first.bytes) / elapsed
	}
}

// emit calls onProgress with the current state. Callers hold mu.
func (t *tracker) emit(finished *FinishedFile) {
	if t.onProgress == nil {
		return
	}
	p := Progress{Completed: t.completed, Failed: t.failed, Total: t.total, Speed: t.speed, Finished: finished}
	for _, f := range t.active {
		p.Active = append(p.Active, ActiveFile{Filename: f.filename, Downloaded: f.downloaded.Load(), Size: f.size.Load()})
	}
	t.onProgress(p)
}

func (t *tracker) start(filename string) *fileProgress {
	f := &fileProgress{filename: filename, received: &t.received}
	f.reset()
	t.mu.Lock()
	defer t.mu.Unlock()
	t.active = append(t.active, f)
	return f
}

func (t *tracker) finish(f *fileProgress, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.active = slices.DeleteFunc(t.active, func(a *fileProgress) bool { return a == f })
	if err != nil {
		t.failed++
	} else {
		t.completed++
	}
	t.emit(&FinishedFile{
		Filename: f.filename,
		Size:     f.downloaded.Load(),
		Cached:   err == nil && !f.fetched.Load(),
		Err:      err,
	})
}
