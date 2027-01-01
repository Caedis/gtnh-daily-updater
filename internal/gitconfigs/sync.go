package gitconfigs

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/caedis/gtnh-daily-updater/internal/fileutil"
)

const syncWorkers = 8

type syncBuffers [2][32768]byte

type syncPool chan *syncBuffers

func copyTrackedItemsToRepo(gameDir, repoDir, side string) error {
	pool := make(syncPool, syncWorkers-1)
	for range cap(pool) {
		pool <- new(syncBuffers)
	}
	var buffers syncBuffers
	for _, item := range trackedItems(side) {
		src, dst := filepath.Join(gameDir, item.Name), filepath.Join(repoDir, item.Name)
		stat := os.Lstat
		if item.IsFile {
			// Store the contents of a linked servers.json.
			stat = os.Stat
		}
		if err := pool.syncItem(src, dst, item.Name == "journeymap", &buffers, stat); err != nil {
			return fmt.Errorf("syncing %s to repo: %w", item.Name, err)
		}
	}
	return nil
}

func (pool syncPool) syncItem(src, dst string, preserveData bool, buffers *syncBuffers, stat func(string) (os.FileInfo, error)) error {
	from, err := stat(src)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	to, err := os.Lstat(dst)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if from == nil || from.Mode()&os.ModeSymlink != 0 {
		if preserveData && to != nil && to.IsDir() {
			return pool.syncChildren("", dst, true, buffers)
		}
		return os.RemoveAll(dst)
	}
	if to != nil && (from.Mode().Type() != to.Mode().Type() || !from.IsDir() && from.Mode().Perm() != to.Mode().Perm()) {
		if err := os.RemoveAll(dst); err != nil {
			return err
		}
		to = nil
	}
	if from.IsDir() {
		if to == nil {
			if preserveData {
				return fileutil.CopyDirExcluding(src, dst, "data")
			}
			return fileutil.CopyDirExcluding(src, dst)
		}
		return pool.syncChildren(src, dst, preserveData, buffers)
	}
	if to != nil && from.Size() == to.Size() {
		equal, err := sameContents(src, dst, buffers)
		if err != nil || equal {
			return err
		}
	}
	// A read-only dst cannot be overwritten in place.
	if err := os.RemoveAll(dst); err != nil {
		return err
	}
	if err := fileutil.CopyFile(src, dst); err != nil {
		return err
	}
	// Git can skip a content change when size and timestamp match its index.
	if to != nil && from.Size() == to.Size() && from.ModTime().Unix() == to.ModTime().Unix() {
		stamp := time.Now()
		if stamp.Unix() == to.ModTime().Unix() {
			stamp = stamp.Add(-time.Second)
		}
		return os.Chtimes(dst, stamp, stamp)
	}
	return nil
}

func (pool syncPool) syncChildren(src, dst string, preserveData bool, buffers *syncBuffers) error {
	var entries []os.DirEntry
	var err error
	if src != "" {
		entries, err = os.ReadDir(src)
		if err != nil {
			return err
		}
	}
	existing, err := os.ReadDir(dst)
	if err != nil {
		return err
	}
	keep := make(map[string]bool, len(entries))
	for _, e := range entries {
		keep[e.Name()] = true
	}
	for _, e := range existing {
		if keep[e.Name()] || preserveData && e.Name() == "data" {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dst, e.Name())); err != nil {
			return err
		}
	}
	var workers sync.WaitGroup
	var firstErr error
	var once sync.Once
	run := func(name string, buf *syncBuffers) {
		err := pool.syncItem(filepath.Join(src, name), filepath.Join(dst, name), false, buf, os.Lstat)
		if err != nil {
			once.Do(func() { firstErr = err })
		}
	}
	for _, e := range entries {
		if preserveData && e.Name() == "data" {
			continue
		}
		select {
		case buf := <-pool:
			workers.Go(func() {
				run(e.Name(), buf)
				pool <- buf
			})
		default:
			run(e.Name(), buffers)
		}
	}
	workers.Wait()
	return firstErr
}

func sameContents(src, dst string, buffers *syncBuffers) (bool, error) {
	a, err := os.Open(src)
	if err != nil {
		return false, err
	}
	defer a.Close()
	b, err := os.Open(dst)
	if err != nil {
		return false, err
	}
	defer b.Close()
	for {
		n, x := io.ReadFull(a, buffers[0][:])
		m, y := io.ReadFull(b, buffers[1][:])
		if x != nil && x != io.EOF && x != io.ErrUnexpectedEOF {
			return false, x
		}
		if y != nil && y != io.EOF && y != io.ErrUnexpectedEOF {
			return false, y
		}
		if !bytes.Equal(buffers[0][:n], buffers[1][:m]) {
			return false, nil
		}
		if x != nil {
			return true, nil
		}
	}
}
