package search

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/stancsz/lite-skill/internal/host"
)

// Only named ranges are instructions. A knowledge article or a past
// observation must never acquire that authority from its search rank.
type Entry struct {
	Next       int    `json:"next_offset,omitempty"`
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	Path       string `json:"path,omitempty"`
	Title      string `json:"title,omitempty"`
	Snippet    string `json:"snippet,omitempty"`
	More       bool   `json:"more,omitempty"`
	text, tags string
}

func terms(s string) string { return strings.Join(tokenize(s), " ") }

func (e *Entry) preview(limit int) {
	if len(e.text) > limit {
		for limit > 0 && !utf8.RuneStart(e.text[limit]) {
			limit--
		}
		e.More = true
		e.Snippet = e.text[:limit]
	} else {
		e.Snippet = e.text
	}
}

func safeDocument(root, name string) bool {
	for _, part := range strings.Split(name, "/") {
		if strings.HasPrefix(part, ".") || privatePathName(part) || strings.EqualFold(part, "personal") {
			return false
		}
		root = filepath.Join(root, part)
		info, err := os.Lstat(root)
		if err != nil || hiddenInfo(info) || isLinkOrReparse(info) {
			return false
		}
	}
	return true
}

func document(root string, m host.Manifest, name string) ([]Entry, string, error) {
	if !safeDocument(root, name) {
		return nil, "", nil
	}
	data, err := m.ReadDeclared(root, name)
	if err != nil {
		return nil, "", err
	}
	meta, body, valid := frontMatter(data)
	if !valid || !utf8.Valid(data) || isPrivateMetadata(meta, "skill") {
		return nil, "", nil
	}
	var tags []byte
	if meta["tags"] != nil {
		tags, _ = json.Marshal(meta["tags"])
	}
	var entries []Entry
	lines := strings.SplitAfter(string(data), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	for _, r := range m.Evidence {
		if r.Path != name {
			continue
		}
		if r.EndLine > len(lines) {
			return nil, "", fmt.Errorf("invalid range %s", r.ID)
		}
		text := strings.TrimSpace(strings.Join(lines[r.StartLine-1:r.EndLine], ""))
		title := r.ID
		if _, t, ok := parseHeading(strings.TrimSpace(lines[r.StartLine-1])); ok {
			title = t
		}
		id := r.ID
		if strings.HasPrefix(id, "wiki:") || strings.HasPrefix(id, "memory:") || strings.HasPrefix(id, "instruction:") {
			id = "instruction:" + id
		}
		entries = append(entries, Entry{ID: id, Kind: "instruction", Title: title, Path: name, text: text, tags: string(tags)})
	}
	// Do not expose adjacent lines of a document with limited evidence grants.
	if len(entries) == 0 && strings.HasPrefix(name, "knowledge/") && isMarkdown(name) {
		fileTitle := metadataString(meta, "title")
		if fileTitle == "" {
			fileTitle = filepath.Base(name)
		}
		for _, s := range splitSections("skill", strings.TrimPrefix(name, "knowledge/"), fileTitle, meta, body, false) {
			// The generated directory is for manual browsing, never a result.
			if name == "knowledge/index.md" && s.title == "Optional sections" {
				continue
			}
			entries = append(entries, Entry{ID: "wiki:" + s.hit.ID, Kind: "reference", Path: name, Title: s.title, text: strings.TrimSpace(s.text), tags: fileTitle + " " + string(tags)})
		}
	}
	return entries, fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

func lessonEntry(id, markdown string) (Entry, error) {
	meta, body, ok := frontMatter([]byte(markdown))
	if !ok || isPrivateMetadata(meta, "skill") {
		return Entry{}, errors.New("lesson unavailable")
	}
	title := metadataString(meta, "title")
	if title == "" {
		title = id
	}
	return Entry{Kind: "experience", ID: "memory:" + id, Title: title, text: strings.TrimSpace(body)}, nil
}
