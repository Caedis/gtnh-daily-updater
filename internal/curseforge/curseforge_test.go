package curseforge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFetchLatestFilePrefersNewestRelease(t *testing.T) {
	files := []File{
		{ID: 100, ReleaseType: 3, FileName: "alpha.jar", DownloadURL: "https://example.com/alpha.jar"},
		{ID: 200, ReleaseType: 1, FileName: "old-release.jar", DownloadURL: "https://example.com/old.jar"},
		{ID: 300, ReleaseType: 1, FileName: "latest-release.jar", DownloadURL: "https://example.com/latest.jar"},
		{ID: 250, ReleaseType: 2, FileName: "beta.jar", DownloadURL: "https://example.com/beta.jar"},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") == "" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(filesResponse{Data: files}); err != nil {
			http.Error(w, "encode error", http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	origBase := baseURL
	origClient := httpClient
	baseURL = srv.URL
	httpClient = srv.Client()
	defer func() {
		baseURL = origBase
		httpClient = origClient
	}()

	got, err := FetchLatestFile(context.Background(), 12345, "", "test-key", 1)
	if err != nil {
		t.Fatalf("FetchLatestFile: %v", err)
	}
	if got.ID != 300 {
		t.Errorf("FetchLatestFile picked file ID %d, want 300", got.ID)
	}
	if got.FileName != "latest-release.jar" {
		t.Errorf("FetchLatestFile picked filename %q, want latest-release.jar", got.FileName)
	}
}

func TestFetchLatestFileChannel(t *testing.T) {
	// served is set per subtest so each case exercises its own file set.
	var served []File
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") == "" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(filesResponse{Data: served})
	}))
	defer srv.Close()

	oldBase, oldClient := baseURL, httpClient
	baseURL, httpClient = srv.URL, srv.Client()
	defer func() { baseURL, httpClient = oldBase, oldClient }()

	file := func(id, relType int) File {
		return File{ID: id, ReleaseType: relType, FileName: "mod.jar", DownloadURL: "https://example.com/mod.jar"}
	}
	const (
		release = 1
		beta    = 2
		alpha   = 3
	)

	tests := []struct {
		name   string
		maxTyp int
		files  []File
		wantID int
	}{
		{name: "release excludes betas", maxTyp: 1, files: []File{file(300, release), file(400, beta)}, wantID: 300},
		{name: "beta picks newest beta when it is newest", maxTyp: 2, files: []File{file(300, release), file(400, beta)}, wantID: 400},
		{name: "beta picks newer release over older beta", maxTyp: 2, files: []File{file(400, beta), file(500, release)}, wantID: 500},
		{name: "alpha picks newest alpha", maxTyp: 3, files: []File{file(400, beta), file(600, alpha)}, wantID: 600},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			served = tt.files
			f, err := FetchLatestFile(context.Background(), 238222, "", "key", tt.maxTyp)
			if err != nil {
				t.Fatalf("FetchLatestFile error: %v", err)
			}
			if f.ID != tt.wantID {
				t.Fatalf("FetchLatestFile(maxTyp=%d) = ID %d, want %d", tt.maxTyp, f.ID, tt.wantID)
			}
		})
	}
}

func TestFetchLatestFileErrorsOnNoReleases(t *testing.T) {
	files := []File{
		{ID: 100, ReleaseType: 3, FileName: "alpha.jar"},
		{ID: 200, ReleaseType: 2, FileName: "beta.jar"},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(filesResponse{Data: files}); err != nil {
			http.Error(w, "encode error", http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	origBase := baseURL
	origClient := httpClient
	baseURL = srv.URL
	httpClient = srv.Client()
	defer func() {
		baseURL = origBase
		httpClient = origClient
	}()

	_, err := FetchLatestFile(context.Background(), 12345, "", "test-key", 1)
	if err == nil {
		t.Fatal("FetchLatestFile: expected error for no releases, got nil")
	}
}

func TestFetchFileReturnsPinnedFile(t *testing.T) {
	want := File{
		ID:          67890,
		ModID:       12345,
		FileName:    "pinned-mod.jar",
		DownloadURL: "https://example.com/pinned-mod.jar",
		ReleaseType: 1,
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(fileResponse{Data: want}); err != nil {
			http.Error(w, "encode error", http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	origBase := baseURL
	origClient := httpClient
	baseURL = srv.URL
	httpClient = srv.Client()
	defer func() {
		baseURL = origBase
		httpClient = origClient
	}()

	got, err := FetchFile(context.Background(), 12345, 67890, "test-key")
	if err != nil {
		t.Fatalf("FetchFile: %v", err)
	}
	if got.ID != want.ID || got.FileName != want.FileName {
		t.Errorf("FetchFile got {ID:%d FileName:%q}, want {ID:%d FileName:%q}", got.ID, got.FileName, want.ID, want.FileName)
	}
}

func TestResolveDownloadURLUsesFieldWhenPresent(t *testing.T) {
	file := File{ID: 100, DownloadURL: "https://example.com/mod.jar"}
	got, err := ResolveDownloadURL(context.Background(), 12345, file, "key")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != file.DownloadURL {
		t.Errorf("got %q, want %q", got, file.DownloadURL)
	}
}

func TestResolveDownloadURLFetchesWhenEmpty(t *testing.T) {
	wantURL := "https://edge.forgecdn.net/files/100/mod.jar"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(downloadURLResponse{Data: wantURL}); err != nil {
			http.Error(w, "encode error", http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	origBase := baseURL
	origClient := httpClient
	baseURL = srv.URL
	httpClient = srv.Client()
	defer func() {
		baseURL = origBase
		httpClient = origClient
	}()

	file := File{ID: 100, DownloadURL: ""}
	got, err := ResolveDownloadURL(context.Background(), 12345, file, "test-key")
	if err != nil {
		t.Fatalf("ResolveDownloadURL: %v", err)
	}
	if got != wantURL {
		t.Errorf("got %q, want %q", got, wantURL)
	}
}

func TestCheckStatusRejectsMissingKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()

	origBase := baseURL
	origClient := httpClient
	baseURL = srv.URL
	httpClient = srv.Client()
	defer func() {
		baseURL = origBase
		httpClient = origClient
	}()

	_, err := FetchLatestFile(context.Background(), 12345, "", "bad-key", 1)
	if err == nil {
		t.Fatal("expected error for 403, got nil")
	}
}

func TestFile_SHA1(t *testing.T) {
	f := File{Hashes: []FileHash{
		{Algo: 2, Value: "deadbeef"},
		{Algo: 1, Value: "abc123"},
	}}
	if got := f.SHA1(); got != "abc123" {
		t.Fatalf("SHA1 = %q, want abc123", got)
	}
	empty := File{}
	if got := empty.SHA1(); got != "" {
		t.Fatalf("SHA1 on empty = %q, want \"\"", got)
	}
}

func TestFetchFile_ParsesHashes(t *testing.T) {
	body := `{"data":{"id":42,"modId":1,"fileName":"x.jar","hashes":[{"value":"AABB","algo":1},{"value":"CCDD","algo":2}]}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, body)
	}))
	defer srv.Close()
	oldBase := baseURL
	oldClient := httpClient
	baseURL = srv.URL
	httpClient = srv.Client()
	defer func() { baseURL = oldBase; httpClient = oldClient }()

	f, err := FetchFile(context.Background(), 1, 42, "key")
	if err != nil {
		t.Fatal(err)
	}
	if f.SHA1() != "AABB" {
		t.Fatalf("SHA1 = %q, want AABB", f.SHA1())
	}
}
