package search

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

const braveEndpoint = "https://api.search.brave.com/res/v1/web/search"

var (
	publicPathPattern  = regexp.MustCompile(`(?i)(?:[a-z]:[\\/]|\\\\[^\\]+\\[^\\]+|(?:^|\s)/[^\s]+)`)
	secretPattern      = regexp.MustCompile(`(?i)(?:\bsk-[a-z0-9_-]{16,}|\bgh[pousr]_[a-z0-9_]{20,}|\bgithub_pat_[a-z0-9_]{20,}|\bxox[baprs]-[a-z0-9-]{12,}|\bAKIA[0-9A-Z]{16}\b|\bAIza[0-9A-Za-z_-]{30,}|\bBearer\s+\S+|-----BEGIN [A-Z ]*PRIVATE KEY-----|\b(?:password|passwd|secret|api[_ -]?key|access[_ -]?token)\s*[:=]\s*\S+)`)
	publicQueryPattern = regexp.MustCompile(`(?i)\b(?:private|personal|confidential)\s+(?:notes?|files?|documents?|path|directory)\b`)
)

type httpClient struct{ client *http.Client }

type webCandidate struct {
	Title       string `json:"title"`
	URL         string `json:"url"`
	Description string `json:"description"`
}

func validatePublicQuery(query string) (string, error) {
	query = strings.TrimSpace(query)
	if query == "" || len([]rune(query)) > 512 || strings.ContainsAny(query, "\r\n\x00") {
		return "", errors.New("public query must be a single explicit query of at most 512 characters")
	}
	if publicPathPattern.MatchString(query) || secretPattern.MatchString(query) || publicQueryPattern.MatchString(query) {
		return "", errors.New("public query rejected because it resembles a private path or secret")
	}
	return query, nil
}

func validateCDPEndpoint(endpoint string) (*url.URL, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "ws" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("CDP endpoint must be an explicit ws:// loopback browser endpoint")
	}
	ip := net.ParseIP(u.Hostname())
	port := u.Port()
	if ip == nil || !ip.IsLoopback() || port == "" || u.Path == "" {
		return nil, errors.New("CDP endpoint must use a loopback IP, explicit port, and browser WebSocket path")
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil || portNumber < 1 || portNumber > 65535 {
		return nil, errors.New("invalid CDP port")
	}
	const prefix = "/devtools/browser/"
	if !strings.HasPrefix(u.Path, prefix) || strings.Contains(strings.TrimPrefix(u.Path, prefix), "/") || strings.TrimPrefix(u.Path, prefix) == "" {
		return nil, errors.New("CDP endpoint must be the explicitly configured browser WebSocket, not a tab or discovery URL")
	}
	for _, r := range strings.TrimPrefix(u.Path, prefix) {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return nil, errors.New("invalid CDP browser endpoint path")
		}
	}
	return u, nil
}

func newBraveClient(roundTripper http.RoundTripper) *httpClient {
	if roundTripper == nil {
		transport := &http.Transport{Proxy: nil, TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 6 * time.Second}
		roundTripper = transport
	}
	return &httpClient{client: &http.Client{
		Transport: roundTripper,
		Timeout:   8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}
}

func searchBrave(ctx context.Context, client *httpClient, key, query string) ([]Hit, error) {
	if client == nil || client.client == nil {
		client = newBraveClient(nil)
	}
	u, _ := url.Parse(braveEndpoint)
	params := u.Query()
	params.Set("q", query)
	u.RawQuery = params.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, errors.New("could not prepare API search")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Subscription-Token", strings.TrimSpace(key))
	req.Header.Set("User-Agent", "lite-skill-search/0.1")
	resp, err := client.client.Do(req)
	if err != nil {
		return nil, errors.New("Brave API search failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, errors.New("Brave API returned a non-success response")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20+1))
	if err != nil || len(body) > 1<<20 {
		return nil, errors.New("Brave API response was unreadable or too large")
	}
	var payload struct {
		Web struct {
			Results []struct {
				Title       string `json:"title"`
				URL         string `json:"url"`
				Description string `json:"description"`
			} `json:"results"`
		} `json:"web"`
	}
	if json.Unmarshal(body, &payload) != nil {
		return nil, errors.New("Brave API response was invalid")
	}
	candidates := make([]webCandidate, 0, len(payload.Web.Results))
	for _, result := range payload.Web.Results {
		candidates = append(candidates, webCandidate{result.Title, result.URL, result.Description})
	}
	return parseWebCandidates(candidates)
}

func searchCDP(parent context.Context, endpoint, engine, query string) ([]Hit, error) {
	if _, err := validateCDPEndpoint(endpoint); err != nil {
		return nil, err
	}
	if engine != "google" && engine != "bing" {
		return nil, errors.New("invalid search engine")
	}
	ctx, cancel := context.WithTimeout(parent, 12*time.Second)
	defer cancel()
	// Use a single dedicated connection and never enumerate targets or attach to a preexisting page.
	dial := websocket.Dialer{HandshakeTimeout: 3 * time.Second}
	conn, _, err := dial.DialContext(ctx, endpoint, nil)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	conn.SetReadLimit(2 << 20)
	end, _ := ctx.Deadline()
	conn.SetReadDeadline(end)
	conn.SetWriteDeadline(end)
	type obj = map[string]any
	seq := 0
	call := func(session, method string, params obj, dst any) error {
		seq++
		msg := obj{"id": seq, "method": method, "params": params}
		if session != "" {
			msg["sessionId"] = session
		}
		if err := conn.WriteJSON(msg); err != nil {
			return err
		}
		for {
			var response struct {
				ID     int
				Result json.RawMessage
				Error  json.RawMessage
			}
			if err := conn.ReadJSON(&response); err != nil {
				return err
			}
			if response.ID != seq {
				continue
			}
			if len(response.Error) > 0 {
				return errors.New("CDP command rejected")
			}
			if dst != nil {
				return json.Unmarshal(response.Result, dst)
			}
			return nil
		}
	}
	var browser struct{ BrowserContextID string }
	if call("", "Target.createBrowserContext", obj{"disposeOnDetach": true}, &browser) != nil || browser.BrowserContextID == "" {
		return nil, errors.New("cannot create isolated context")
	}
	defer call("", "Target.disposeBrowserContext", obj{"browserContextId": browser.BrowserContextID}, nil)
	var page struct{ TargetID string }
	if call("", "Target.createTarget", obj{"url": "about:blank", "background": true, "browserContextId": browser.BrowserContextID}, &page) != nil || page.TargetID == "" {
		return nil, errors.New("cannot create owned target")
	}
	var attached struct{ SessionID string }
	if call("", "Target.attachToTarget", obj{"targetId": page.TargetID, "flatten": true}, &attached) != nil || attached.SessionID == "" {
		return nil, errors.New("cannot attach owned page")
	}
	if err := call(attached.SessionID, "Page.navigate", obj{"url": engineSearchURL(engine, query)}, nil); err != nil {
		return nil, err
	}
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
		var payload struct {
			Result struct{ Value json.RawMessage }
		}
		err := call(attached.SessionID, "Runtime.evaluate", obj{"expression": extractionScript(engine), "returnByValue": true}, &payload)
		if err != nil {
			return nil, err
		}
		hits, err := parseCDPPayload(payload.Result.Value, engine)
		if err == nil && len(hits) > 0 {
			return hits, nil
		}
	}

}

func engineSearchURL(engine, query string) string {
	base := "https://www.google.com/search"
	if engine == "bing" {
		base = "https://www.bing.com/search"
	}
	u, _ := url.Parse(base)
	values := u.Query()
	values.Set("q", query)
	u.RawQuery = values.Encode()
	return u.String()
}

func extractionScript(engine string) string {
	if engine == "bing" {
		return `Array.from(document.querySelectorAll("li.b_algo h2 a[href]")).slice(0,10).map(a=>({title:(a.innerText||a.textContent||"").trim(),url:a.href,description:(a.closest("li.b_algo")?.querySelector(".b_caption p")?.innerText||"").trim()}))`
	}
	return `Array.from(document.querySelectorAll("div.MjjYud a[href],a[jsname='UWckNb'][href]")).slice(0,10).map(a=>({title:(a.querySelector("h3")?.innerText||a.innerText||"").trim(),url:a.href,description:(a.closest("div.MjjYud")?.querySelector(".VwiC3b")?.innerText||"").trim()}))`
}

func parseCDPPayload(payload []byte, engine string) ([]Hit, error) {
	if engine != "google" && engine != "bing" {
		return nil, errors.New("invalid extraction engine")
	}
	var candidates []webCandidate
	if err := json.Unmarshal(payload, &candidates); err != nil {
		return nil, errors.New("invalid CDP extraction payload")
	}
	return parseWebCandidates(candidates)
}

func parseWebCandidates(candidates []webCandidate) ([]Hit, error) {
	hits := make([]Hit, 0, len(candidates))
	seen := map[string]bool{}
	for _, candidate := range candidates {
		title := compactSnippet(strings.TrimSpace(candidate.Title))
		snippet := compactSnippet(strings.TrimSpace(candidate.Description))
		citation, ok := safeCitationURL(candidate.URL)
		if !ok || title == "" || seen[citation] {
			continue
		}
		seen[citation] = true
		u, _ := url.Parse(citation)
		digest := sha256.Sum256([]byte(citation))
		hits = append(hits, Hit{ID: "url-" + hex.EncodeToString(digest[:12]), Source: "web:" + strings.ToLower(u.Hostname()), Title: title, Snippet: snippet, URL: citation})
		if len(hits) == 5 {
			break
		}
	}
	return hits, nil
}

func safeCitationURL(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.User != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") || secretPattern.MatchString(raw) {
		return "", false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if !strings.Contains(host, ".") || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") || host == "localhost" {
		return "", false
	}
	if u.Port() != "" && u.Port() != "80" && u.Port() != "443" {
		return "", false
	}
	if ip := net.ParseIP(host); ip != nil && (ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified()) {
		return "", false
	}
	if host == "google.com" || strings.HasSuffix(host, ".google.com") || host == "bing.com" || strings.HasSuffix(host, ".bing.com") {
		return "", false
	}
	u.Fragment = ""
	return u.String(), true
}
