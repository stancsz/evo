package search

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/stancsz/lite-skill/internal/host"
	"github.com/stancsz/lite-skill/internal/learning"
)

type Request struct {
	Offset    int
	Query, ID string
	Scope     learning.Scope
}

// Drop common English glue words, and use adjacent Han pairs for
// multi-character words to avoid matching one unrelated character.
func queryTerms(q string) []string {
	var out []string
	single := utf8.RuneCountInString(strings.TrimSpace(q)) == 1
	for _, w := range unique(tokenize(q)) {
		switch w {
		case "the", "an", "a", "and", "or", "to", "of", "in", "on", "for", "how", "i", "do", "can", "what", "is", "with", "my", "please":
			continue
		}
		r, n := utf8.DecodeRuneInString(w)
		if !single && n == len(w) && isHan(r) {
			continue
		}
		out = append(out, w)
	}
	if len(out) == 0 {
		return unique(tokenize(q))
	}
	return out
}

func matchLesson(scope learning.Scope, tokens []string, id string) (Entry, error) {
	key := strings.TrimPrefix(id, "memory:")
	lessons, err := learning.Recall(context.Background(), scope, key)
	if err != nil {
		return Entry{}, err
	}
	var best Entry
	bestScore := 0
	for _, lesson := range lessons {
		e, err := lessonEntry(lesson.EvidenceID, lesson.Markdown)
		if err != nil {
			continue
		}
		if id != "" {
			if e.ID == id {
				return e, nil
			}
			continue
		}
		words := map[string]int{}
		for _, w := range tokenize(e.text) {
			words[w] = 1
		}
		for _, w := range tokenize(e.Title + " " + lesson.EvidenceID) {
			words[w] = 3
		}
		score := 0
		for _, t := range tokens {
			score += words[t]
		}
		if score > bestScore {
			bestScore = score
			best = e
		}
	}
	return best, nil
}

// Retrieve is called between the workflow gates. A missing scope cannot
// enable recall, even if a skill supplies its own version or trigger.
func Retrieve(root string, r Request) ([]Entry, error) {
	abs, m, err := host.LoadManifest(root)
	if err != nil {
		return nil, err
	}
	if r.Offset < 0 || r.Offset > 1<<20 {
		return nil, errors.New("invalid offset")
	}
	if len(r.Query) > 4096 {
		return nil, errors.New("query too long")
	}
	tokens := queryTerms(r.Query)
	if r.ID == "" && (len(tokens) == 0 || len(tokens) > 128) {
		return nil, errors.New("expected 1 to 128 query terms")
	}
	memory := strings.HasPrefix(r.ID, "memory:")
	var lesson Entry
	if r.Scope != (learning.Scope{}) {
		if r.Scope.SkillID != m.Name || r.Scope.Trigger == "" || r.Scope.Version == "" {
			return nil, errors.New("expected matching --skill, --version and --trigger")
		}
		if r.ID == "" || memory {
			lesson, err = matchLesson(r.Scope, tokens, r.ID)
			if err != nil {
				return nil, err
			}
		}
	}
	items := []Entry{}
	if !memory {
		c, err := openCatalog(abs, m, "")
		if err != nil {
			return nil, err
		}
		defer c.db.Close()
		items, err = c.find(tokens, r.ID)
		if err != nil {
			return nil, err
		}
	}
	if lesson.ID != "" {
		if len(items) > 2 {
			items = items[:2]
		}
		items = append(items, lesson)
	}
	if r.ID != "" && len(items) == 0 {
		return nil, errors.New("entry unavailable in this scope")
	}
	for i := range items {
		e := &items[i]
		if len(e.Title) > 96 || strings.EqualFold(e.Title, e.ID) {
			e.Title = ""
		}
		if len(e.Path) > 144 {
			e.Path = ""
		}
		switch {
		case r.ID != "":
			if r.Offset > len(e.text) || r.Offset < len(e.text) && !utf8.RuneStart(e.text[r.Offset]) {
				return nil, errors.New("invalid UTF-8 byte offset")
			}
			e.text = e.text[r.Offset:]
			e.preview(3000)
		case i == 0:
			e.preview(760)
		case e.Kind == "experience":
			e.preview(240)
		default:
			e.More = true
		}
		if e.More && e.Snippet != "" {
			e.Next = r.Offset + len(e.Snippet)
		}
	}
	// Bound the serialized payload too. Escaping control characters can
	// expand even a short snippet well beyond the intended byte budget.
	limit := 1800
	if r.ID != "" {
		limit = 4000
	}
	for {
		data, err := json.Marshal(items)
		if err != nil {
			return nil, err
		}
		if len(data) <= limit {
			return items, nil
		}
		largest := -1
		for i := range items {
			items[i].Title = ""
			items[i].Path = ""
			if len(items[i].Snippet) > 16 && (largest < 0 || len(items[i].Snippet) > len(items[largest].Snippet)) {
				largest = i
			}
		}
		if largest < 0 {
			return nil, errors.New("entry metadata exceeds retrieval budget")
		}
		e := &items[largest]
		e.preview(len(e.Snippet) / 2)
		e.Next = r.Offset + len(e.Snippet)
	}
}
