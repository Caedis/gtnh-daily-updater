package selfupdate

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func writeZip(t *testing.T, dir string, entries map[string][]byte) (string, string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zw.Create: %v", err)
		}
		if _, err := w.Write(body); err != nil {
			t.Fatalf("write entry: %v", err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zw.Close: %v", err)
	}
	path := filepath.Join(dir, "asset.zip")
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	sum := sha256.Sum256(buf.Bytes())
	return path, hex.EncodeToString(sum[:])
}

func TestDownloadChecksHash(t *testing.T) {
	path, sum := writeZip(t, t.TempDir(), map[string][]byte{BinaryName(): []byte("hello")})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, path) }))
	defer server.Close()

	for hash, ok := range map[string]bool{sum: true, "00": false} {
		// The deadline cuts the retry waits short.
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		dir := filepath.Join(t.TempDir(), "new")
		got, err := Download(ctx, &LatestInfo{AssetName: "tool.zip", AssetURL: server.URL, SHA256: hash}, dir)
		if (err == nil) != ok {
			t.Fatalf("hash %s: err = %v, want success %v", hash, err, ok)
		}
		entries, err := os.ReadDir(dir)
		if err != nil || (len(entries) == 1) != ok || ok && got != filepath.Join(dir, "tool.zip") {
			t.Errorf("hash %s: path %q, files %v, %v", hash, got, entries, err)
		}
	}
}

func TestExtractBinary(t *testing.T) {
	dir := t.TempDir()
	body := []byte("binary-bytes")
	path, _ := writeZip(t, dir, map[string][]byte{BinaryName(): body})

	dest := filepath.Join(dir, "out")
	if err := ExtractBinary(path, dest); err != nil {
		t.Fatalf("ExtractBinary: %v", err)
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !bytes.Equal(got, body) {
		t.Fatalf("contents mismatch: %q", got)
	}
	info, err := os.Stat(dest)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o100 == 0 {
		t.Fatalf("binary not executable: %v", info.Mode())
	}
}

func TestExtractBinaryMissingEntry(t *testing.T) {
	dir := t.TempDir()
	path, _ := writeZip(t, dir, map[string][]byte{"README.md": []byte("x")})
	if err := ExtractBinary(path, filepath.Join(dir, "out")); err == nil {
		t.Fatal("expected error for missing binary entry")
	}
}

func TestReplace(t *testing.T) {
	dir := t.TempDir()
	current := filepath.Join(dir, "current")
	if err := os.WriteFile(current, []byte("old"), 0o755); err != nil {
		t.Fatalf("WriteFile current: %v", err)
	}
	newBin := filepath.Join(dir, "new")
	if err := os.WriteFile(newBin, []byte("new"), 0o755); err != nil {
		t.Fatalf("WriteFile new: %v", err)
	}

	if err := Replace(current, newBin); err != nil {
		t.Fatalf("Replace: %v", err)
	}
	got, err := os.ReadFile(current)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(got) != "new" {
		t.Fatalf("after replace contents=%q want %q", got, "new")
	}
}
