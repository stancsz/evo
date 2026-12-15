package search

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) { return f(request) }

func TestLocalSearchRankingMetadataAndRetrieval(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "b.md", "---\ntitle: Network Notes\nokf:\n  id: project-8\n  license: CC-BY\n---\n# Gateway\nUse the local gateway for search.")
	writeFixture(t, root, "a.md", "---\ntitle: Network Notes\nokf:\n  id: project-8\n---\n# Gateway\nUse the local gateway for search.")
	hits, err := SearchLocal(root, "wiki", "local gateway")
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 || hits[0].Path != "a.md" || hits[1].Path != "b.md" {
		t.Fatalf("unexpected deterministic ordering: %#v", hits)
	}
	if hits[0].Metadata["okf"].(map[string]any)["id"] != "project-8" {
		t.Fatalf("OKF metadata missing: %#v", hits[0].Metadata)
	}
	first, err := SearchLocal(root, "wiki", "local gateway")
	if err != nil || first[0].ID != hits[0].ID {
		t.Fatalf("unstable ID across searches: %v %v", first, err)
	}
	retrieved, err := RetrieveLocal(root, "wiki", hits[0].ID)
	if err != nil || !strings.Contains(retrieved.Content, "# Gateway") || retrieved.ID != hits[0].ID {
		t.Fatalf("section retrieval failed: %#v %v", retrieved, err)
	}
}

func TestLocalIsolationSkipsHiddenPrivateAndSymlink(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	writeFixture(t, outside, "outside.md", "# Private\nneedlematch outside")
	writeFixture(t, root, "visible.md", "# Public\nneedlematch visible")
	writeFixture(t, root, ".hidden.md", "# Hidden\nneedlematch hidden")
	writeFixture(t, root, "private.md", "---\nprivate: true\n---\n# Private\nneedlematch private")
	if err := os.Symlink(filepath.Join(outside, "outside.md"), filepath.Join(root, "escape.md")); err == nil {
		t.Cleanup(func() { _ = os.Remove(filepath.Join(root, "escape.md")) })
	}
	hits, err := SearchLocal(root, "project", "needlematch")
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Path != "visible.md" {
		t.Fatalf("unexpected isolation results: %#v", hits)
	}
	other, err := SearchLocal(outside, "project", "needlematch")
	if err != nil || len(other) != 1 || other[0].Path != "outside.md" {
		t.Fatalf("search escaped or failed on independent root: %#v %v", other, err)
	}
}

func TestPersonalRequiresExplicitOptIn(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "memo.md", "# Quiet\npersonalneedle")
	var out strings.Builder
	err := run([]string{"--root", root, "--query", "personalneedle"}, &out, os.LookupEnv, nil, nil)
	if err == nil {
		t.Fatal("personal root was accepted without explicit scope or opt-in")
	}
	out.Reset()
	err = run([]string{"--root", root, "--personal", "--query", "personalneedle"}, &out, os.LookupEnv, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var result output
	if err := json.Unmarshal([]byte(out.String()), &result); err != nil || len(result.Results) != 1 || result.Results[0].Source != "personal" {
		t.Fatalf("explicit personal search failed: %#v %v", result, err)
	}
}

func TestPublicQueryRefusalPrecedesProviders(t *testing.T) {
	called := false
	envRead := false
	lookup := func(string) (string, bool) { envRead = true; return "", false }
	cdp := func(context.Context, string, string, string) ([]Hit, error) { called = true; return nil, nil }
	for _, query := range []string{`C:\Users\Example\notes.md`, `\\server\share\file.md`, `token=ghp_abcdefghijklmnopqrstuvwxyz012345`, "my private notes folder"} {
		err := run([]string{"--web", "--public-query", query, "--provider", "api"}, io.Discard, lookup, cdp, nil)
		if err == nil {
			t.Errorf("accepted private-looking query %q", query)
		}
	}
	if called || envRead {
		t.Fatalf("provider touched before validation: cdp=%v env=%v", called, envRead)
	}
}

func TestCDPEndpointAndExtractionFixtures(t *testing.T) {
	for _, endpoint := range []string{"http://127.0.0.1:9222/devtools/browser/id", "ws://localhost:9222/devtools/browser/id", "ws://10.0.0.2:9222/devtools/browser/id", "ws://127.0.0.1:9222/devtools/page/id", "ws://127.0.0.1:9222/", "ws://user@127.0.0.1:9222/devtools/browser/id"} {
		if _, err := validateCDPEndpoint(endpoint); err == nil {
			t.Errorf("accepted unsafe endpoint %q", endpoint)
		}
	}
	if _, err := validateCDPEndpoint("ws://127.0.0.1:9222/devtools/browser/abc-123"); err != nil {
		t.Fatal(err)
	}
	payload := []byte(`[{"title":"Useful page","url":"https://docs.example.org/guide","description":"Public result"},{"title":"Local","url":"http://127.0.0.1/admin","description":"private"},{"title":"Unsafe","url":"file:///C:/secret","description":"hidden"},{"title":"Duplicate","url":"https://docs.example.org/guide","description":"duplicate"}]`)
	hits, err := parseCDPPayload(payload, "google")
	if err != nil || len(hits) != 1 || hits[0].URL != "https://docs.example.org/guide" || hits[0].Source != "web:docs.example.org" {
		t.Fatalf("bad CDP extraction: %#v %v", hits, err)
	}
	if _, err := parseCDPPayload(payload, "other"); err == nil {
		t.Fatal("accepted invalid extraction engine")
	}
}

func TestCDPRemainsDisabledBeforeProviderCall(t *testing.T) {
	called := false
	cdp := func(context.Context, string, string, string) ([]Hit, error) {
		called = true
		return nil, errors.New("should not run")
	}
	err := run([]string{"--web", "--public-query", "public weather forecast", "--cdp-endpoint", "ws://127.0.0.1:9222/devtools/browser/id", "--cdp-isolated"}, io.Discard, os.LookupEnv, cdp, nil)
	if err == nil || called {
		t.Fatalf("unsafe CDP reached provider: err=%v called=%v", err, called)
	}
}

func TestBraveMockTransportAndNoRedirect(t *testing.T) {
	var requestCount int
	client := newBraveClient(roundTripFunc(func(request *http.Request) (*http.Response, error) {
		requestCount++
		if request.URL.String() != braveEndpoint+"?q=public+weather" {
			t.Errorf("unexpected URL: %s", request.URL)
		}
		if request.Header.Get("X-Subscription-Token") != "test-only-key" {
			t.Error("API key header missing")
		}
		body := `{"web":{"results":[{"title":"Weather","url":"https://weather.example.org","description":"Forecast"}]}}`
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	var out strings.Builder
	err := run([]string{"--web", "--public-query", "public weather", "--provider", "api"}, &out, func(key string) (string, bool) {
		if key != "BRAVE_SEARCH_API_KEY" {
			t.Errorf("unexpected env lookup: %s", key)
		}
		return "test-only-key", true
	}, nil, client)
	if err != nil || requestCount != 1 {
		t.Fatalf("mock API failed: %v, calls=%d", err, requestCount)
	}
	if strings.Contains(out.String(), "test-only-key") || !strings.Contains(out.String(), "weather.example.org") {
		t.Fatalf("bad API output: %s", out.String())
	}
	redirects := 0
	redirectClient := newBraveClient(roundTripFunc(func(*http.Request) (*http.Response, error) {
		redirects++
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": []string{"https://evil.example.org/"}}, Body: io.NopCloser(strings.NewReader("redirect"))}, nil
	}))
	if _, err := searchBrave(context.Background(), redirectClient, "test-only-key", "public weather"); err == nil || redirects != 1 {
		t.Fatalf("redirect response was followed or accepted: err=%v requests=%d", err, redirects)
	}
}

func writeFixture(t *testing.T, root, name, content string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
