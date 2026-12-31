package manifest

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type stubTransport string

func (s stubTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(s)))}, nil
}

func TestFetch(t *testing.T) {
	old := http.DefaultClient
	defer func() { http.DefaultClient = old }()
	fetch := func(body string) (*DailyManifest, error) {
		http.DefaultClient = &http.Client{Transport: stubTransport(body)}
		return Fetch(context.Background(), ModeDaily)
	}

	m, err := fetch(`{"schema_version":2,"mods":{"angelica":{"side":"CLIENT","version_tag":"2.2.62"}}}`)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	names := map[string]string{"angelica": "Angelica"}
	nameForID := func(id string) (string, bool) { n, ok := names[id]; return n, ok }
	if err := m.ResolveNames(nameForID); err != nil {
		t.Fatalf("ResolveNames: %v", err)
	}
	if got := m.Mods["Angelica"]; len(m.Mods) != 1 || got != (ModInfo{Version: "2.2.62", Side: "CLIENT"}) {
		t.Fatalf("Mods = %+v", m.Mods)
	}
	if err := m.ResolveNames(nameForID); err == nil {
		t.Fatal("ResolveNames accepted an unknown ID")
	}

	// These must fail rather than parse as an empty mod list.
	for _, body := range []string{
		`{"github_mods":{"Angelica":{"version":"2.2.62","side":"CLIENT"}}}`,
		`{"schema_version":3,"mods":{}}`,
		`{"schema_version":2}`,
	} {
		if _, err := fetch(body); err == nil {
			t.Errorf("Fetch accepted %s", body)
		}
	}
}

func TestParseMode(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "empty defaults daily", input: "", want: ModeDaily},
		{name: "daily", input: "daily", want: ModeDaily},
		{name: "experimental", input: "experimental", want: ModeExperimental},
		{name: "case and whitespace normalized", input: "  ExPeRiMeNtAl ", want: ModeExperimental},
		{name: "invalid", input: "beta", wantErr: true},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := ParseMode(tt.input)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("ParseMode(%q) expected error", tt.input)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseMode(%q) returned error: %v", tt.input, err)
			}
			if got != tt.want {
				t.Fatalf("ParseMode(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestURLForMode(t *testing.T) {
	t.Parallel()

	url, err := URLForMode(ModeDaily)
	if err != nil {
		t.Fatalf("URLForMode(daily) returned error: %v", err)
	}
	if url != DailyManifestURL {
		t.Fatalf("URLForMode(daily) = %q, want %q", url, DailyManifestURL)
	}

	url, err = URLForMode(ModeExperimental)
	if err != nil {
		t.Fatalf("URLForMode(experimental) returned error: %v", err)
	}
	if url != ExperimentalManifestURL {
		t.Fatalf("URLForMode(experimental) = %q, want %q", url, ExperimentalManifestURL)
	}
}
