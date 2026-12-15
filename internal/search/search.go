package search

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"strings"
)

type Hit struct {
	ID       string         `json:"id"`
	Source   string         `json:"source"`
	Path     string         `json:"path,omitempty"`
	Section  string         `json:"section,omitempty"`
	Title    string         `json:"title"`
	Snippet  string         `json:"snippet,omitempty"`
	Content  string         `json:"content,omitempty"`
	URL      string         `json:"url,omitempty"`
	Metadata map[string]any `json:"metadata,omitempty"`
	Score    int            `json:"score,omitempty"`
}

type output struct {
	Mode    string `json:"mode"`
	Query   string `json:"query,omitempty"`
	Results []Hit  `json:"results"`
}

type cdpSearchFunc func(context.Context, string, string, string) ([]Hit, error)

func Main(args []string) error {
	return run(args, os.Stdout, os.LookupEnv, searchCDP, newBraveClient(nil))
}

func run(args []string, out io.Writer, lookupEnv func(string) (string, bool), cdp cdpSearchFunc, apiClient *httpClient) error {
	fs := flag.NewFlagSet("search", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var root, scope, query, publicQuery, id, provider, engine, endpoint string
	var personal, web, isolated bool
	fs.StringVar(&root, "root", "", "explicit local search root")
	fs.StringVar(&scope, "scope", "", "local scope: skill, project, or wiki")
	fs.BoolVar(&personal, "personal", false, "explicitly allow personal-root search")
	fs.StringVar(&query, "query", "", "local search terms")
	fs.StringVar(&id, "id", "", "retrieve one local section by stable ID")
	fs.BoolVar(&web, "web", false, "explicitly use public web search")
	fs.StringVar(&publicQuery, "public-query", "", "explicit public query; never derived from local search")
	fs.StringVar(&provider, "provider", "cdp", "web provider: cdp or api")
	fs.StringVar(&engine, "engine", "google", "web engine: google or bing")
	fs.StringVar(&endpoint, "cdp-endpoint", "", "explicit loopback Chrome browser WebSocket endpoint")
	fs.BoolVar(&isolated, "cdp-isolated", false, "confirm endpoint is dedicated and credential-free")
	if err := fs.Parse(args); err != nil {
		return errors.New("invalid search arguments")
	}
	if fs.NArg() != 0 {
		return errors.New("unexpected positional arguments")
	}
	if web {
		if publicQuery == "" || query != "" || id != "" || root != "" || scope != "" || personal {
			return errors.New("web search requires --public-query and cannot combine with local search options")
		}
		cleanQuery, err := validatePublicQuery(publicQuery)
		if err != nil {
			return err
		}
		var hits []Hit
		switch provider {
		case "cdp":
			if !isolated {
				return errors.New("CDP requires --cdp-isolated for a dedicated credential-free browser endpoint")
			}
			if _, err := validateCDPEndpoint(endpoint); err != nil {
				return err
			}
			if !cdpDiscoveryVerified {
				return errors.New("CDP is disabled until pinned Chromium target-discovery scope is verified")
			}
			if engine != "google" && engine != "bing" {
				return errors.New("web engine must be google or bing")
			}
			if cdp == nil {
				return errors.New("CDP provider unavailable")
			}
			hits, err = cdp(context.Background(), endpoint, engine, cleanQuery)
			if err != nil {
				return errors.New("CDP search failed")
			}
		case "api":
			if endpoint != "" || isolated {
				return errors.New("CDP options cannot be used with the API provider")
			}
			key, ok := lookupEnv("BRAVE_SEARCH_API_KEY")
			if !ok || strings.TrimSpace(key) == "" {
				return errors.New("API provider requires BRAVE_SEARCH_API_KEY")
			}
			hits, err = searchBrave(context.Background(), apiClient, key, cleanQuery)
			if err != nil {
				return err
			}
		default:
			return errors.New("web provider must be cdp or api")
		}
		return writeJSON(out, output{Mode: "web", Query: cleanQuery, Results: limitHits(hits)})
	}
	if publicQuery != "" || endpoint != "" || isolated || provider != "cdp" || engine != "google" {
		return errors.New("web provider options require --web")
	}
	if root == "" {
		return errors.New("local search requires an explicit --root")
	}
	if personal {
		if scope != "" {
			return errors.New("--personal cannot be combined with --scope")
		}
		scope = "personal"
	} else if scope != "skill" && scope != "project" && scope != "wiki" {
		return errors.New("local search requires --scope skill, project, or wiki; personal requires --personal --root")
	}
	if id != "" {
		if query != "" {
			return errors.New("--id retrieval cannot be combined with --query")
		}
		hit, err := RetrieveLocal(root, scope, id)
		if err != nil {
			return errors.New("section retrieval failed")
		}
		return writeJSON(out, output{Mode: "local", Results: []Hit{hit}})
	}
	if strings.TrimSpace(query) == "" {
		return errors.New("local search requires --query or --id")
	}
	hits, err := SearchLocal(root, scope, query)
	if err != nil {
		return err
	}
	return writeJSON(out, output{Mode: "local", Query: strings.TrimSpace(query), Results: hits})
}

func writeJSON(out io.Writer, value any) error {
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	return enc.Encode(value)
}

func limitHits(hits []Hit) []Hit {
	if len(hits) > 5 {
		return hits[:5]
	}
	if hits == nil {
		return []Hit{}
	}
	return hits
}
