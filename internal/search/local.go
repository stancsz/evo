package search

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

const maxDocumentBytes = 1 << 20
const maxFrontMatterBytes = 64 << 10

type section struct {
	hit   Hit
	text  string
	title string
}

func SearchLocal(root, scope, query string) ([]Hit, error) {
	sections, err := collectSections(root, scope)
	if err != nil {
		return nil, err
	}
	queryTokens := unique(tokenize(query))
	if len(queryTokens) == 0 {
		return []Hit{}, nil
	}
	results := make([]Hit, 0, len(sections))
	for _, item := range sections {
		score := scoreSection(item, query, queryTokens)
		if score == 0 {
			continue
		}
		hit := item.hit
		hit.Score = score
		hit.Snippet = compactSnippet(item.text)
		results = append(results, hit)
	}
	sort.Slice(results, func(i, j int) bool {
		if results[i].Score != results[j].Score {
			return results[i].Score > results[j].Score
		}
		if strings.ToLower(results[i].Path) != strings.ToLower(results[j].Path) {
			return strings.ToLower(results[i].Path) < strings.ToLower(results[j].Path)
		}
		if results[i].Path != results[j].Path {
			return results[i].Path < results[j].Path
		}
		return results[i].ID < results[j].ID
	})
	return limitHits(results), nil
}

func RetrieveLocal(root, scope, id string) (Hit, error) {
	if id == "" {
		return Hit{}, errors.New("empty section ID")
	}
	sections, err := collectSections(root, scope)
	if err != nil {
		return Hit{}, err
	}
	for _, item := range sections {
		if item.hit.ID == id {
			hit := item.hit
			hit.Content = item.text
			return hit, nil
		}
	}
	return Hit{}, errors.New("section not found")
}

func collectSections(root, scope string) ([]section, error) {
	if scope != "skill" && scope != "project" && scope != "wiki" && scope != "personal" {
		return nil, errors.New("invalid local scope")
	}
	abs, err := validateRoot(root)
	if err != nil {
		return nil, err
	}
	sections := make([]section, 0)
	err = filepath.WalkDir(abs, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if path == abs {
				return walkErr
			}
			return nil
		}
		if path == abs {
			return nil
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(entry.Name(), ".") || hiddenInfo(info) || privatePathName(entry.Name()) || (!scopeAllowsPersonal(scope) && strings.EqualFold(entry.Name(), "personal")) || isLinkOrReparse(info) {
			if entry.IsDir() || info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() || !isMarkdown(path) || !info.Mode().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(abs, path)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return nil
		}
		data, err := readContainedFile(path, info)
		if err != nil || len(data) > maxDocumentBytes {
			return nil
		}
		metadata, body, valid := frontMatter(data)
		if !valid || isPrivateMetadata(metadata, scope) {
			return nil
		}
		fileTitle := metadataString(metadata, "title")
		if fileTitle == "" {
			fileTitle = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		}
		rel = filepath.ToSlash(rel)
		sections = append(sections, parseSections(scope, rel, fileTitle, metadata, body)...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return sections, nil
}

func validateRoot(root string) (string, error) {
	if strings.TrimSpace(root) == "" {
		return "", errors.New("empty root")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(abs, `\\`) || strings.HasPrefix(abs, `//`) {
		return "", errors.New("network search roots are not allowed")
	}
	info, err := os.Lstat(abs)
	if err != nil || !info.IsDir() || isLinkOrReparse(info) || hiddenInfo(info) || strings.HasPrefix(filepath.Base(abs), ".") || privatePathName(filepath.Base(abs)) {
		return "", errors.New("root must be an explicit visible local directory")
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil || !samePath(abs, resolved) {
		return "", errors.New("symlink roots are not allowed")
	}
	return abs, nil
}

func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if filepath.Separator == '\\' {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func scopeAllowsPersonal(scope string) bool { return scope == "personal" }

func privatePathName(name string) bool {
	switch strings.ToLower(name) {
	case "private", "secret", "secrets", "hidden":
		return true
	default:
		return false
	}
}

func isMarkdown(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".md" || ext == ".markdown"
}

func readContainedFile(path string, expected fs.FileInfo) ([]byte, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || !samePath(path, resolved) {
		return nil, errors.New("symlink path")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(expected, actual) || !actual.Mode().IsRegular() {
		return nil, errors.New("file changed during read")
	}
	return io.ReadAll(io.LimitReader(f, maxDocumentBytes+1))
}

func frontMatter(data []byte) (map[string]any, string, bool) {
	text := strings.TrimPrefix(string(data), "\ufeff")
	lines := strings.SplitAfter(text, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return nil, text, true
	}
	end, frontBytes := -1, 0
	for i := 1; i < len(lines); i++ {
		frontBytes += len(lines[i])
		line := strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(lines[i], "\n"), "\r"))
		if line == "---" || line == "..." {
			end = i
			break
		}
		if frontBytes > maxFrontMatterBytes {
			return nil, "", false
		}
	}
	if end < 0 {
		return nil, "", false
	}
	var raw any
	if err := yaml.Unmarshal([]byte(strings.Join(lines[1:end], "")), &raw); err != nil {
		return nil, "", false
	}
	metadata := normalizeMap(raw)
	if metadata == nil {
		metadata = map[string]any{}
	}
	return metadata, strings.Join(lines[end+1:], ""), true
}

func normalizeMap(value any) map[string]any {
	result := make(map[string]any)
	switch values := value.(type) {
	case map[string]any:
		for key, item := range values {
			result[key] = normalizeValue(item)
		}
	case map[any]any:
		for key, item := range values {
			if text, ok := key.(string); ok {
				result[text] = normalizeValue(item)
			}
		}
	default:
		return nil
	}
	return result
}

func normalizeValue(value any) any {
	switch item := value.(type) {
	case map[string]any, map[any]any:
		return normalizeMap(item)
	case []any:
		out := make([]any, len(item))
		for i, nested := range item {
			out[i] = normalizeValue(nested)
		}
		return out
	default:
		return value
	}
}

func isPrivateMetadata(metadata map[string]any, scope string) bool {
	for key, value := range metadata {
		normalized := strings.ToLower(strings.NewReplacer("_", "", "-", "", " ", "").Replace(key))
		switch normalized {
		case "private", "hidden", "secret", "sensitive":
			if truthy(value) {
				return true
			}
		case "personal":
			if truthy(value) && scope != "personal" {
				return true
			}
		case "visibility", "classification", "access":
			text := strings.ToLower(strings.TrimSpace(fmt.Sprint(value)))
			if text == "private" || text == "secret" || text == "sensitive" || text == "hidden" {
				return true
			}
		}
	}
	return false
}

func truthy(value any) bool {
	switch item := value.(type) {
	case bool:
		return item
	case string:
		switch strings.ToLower(strings.TrimSpace(item)) {
		case "true", "yes", "1", "on":
			return true
		}
	case int:
		return item != 0
	}
	return false
}

func metadataString(metadata map[string]any, key string) string {
	for name, value := range metadata {
		if strings.EqualFold(name, key) {
			if text, ok := value.(string); ok {
				return strings.TrimSpace(text)
			}
		}
	}
	return ""
}

func parseSections(scope, relPath, fileTitle string, metadata map[string]any, body string) []section {
	return splitSections(scope, relPath, fileTitle, metadata, body, true)
}

// Ad hoc search keeps a heading's subtree. On-demand retrieval returns
// just its own text and makes child headings independently addressable.
func splitSections(scope, relPath, fileTitle string, metadata map[string]any, body string, includeChildren bool) []section {
	type heading struct {
		start, level int
		title        string
	}
	lines := strings.SplitAfter(body, "\n")
	headings := make([]heading, 0)
	offset := 0
	for _, line := range lines {
		trimmed := strings.TrimRight(line, "\r\n")
		if level, title, ok := parseHeading(trimmed); ok {
			headings = append(headings, heading{offset, level, title})
		}
		offset += len(line)
	}
	if len(headings) == 0 {
		return []section{newSection(scope, relPath, "intro", fileTitle, fileTitle, metadata, body)}
	}
	sections := make([]section, 0, len(headings)+1)
	if strings.TrimSpace(body[:headings[0].start]) != "" {
		sections = append(sections, newSection(scope, relPath, "intro", fileTitle, fileTitle, metadata, body[:headings[0].start]))
	}
	counts := map[string]int{}
	for i, heading := range headings {
		end := len(body)
		for j := i + 1; j < len(headings); j++ {
			if !includeChildren || headings[j].level <= heading.level {
				end = headings[j].start
				break
			}
		}
		anchor := slug(heading.title)
		counts[anchor]++
		if counts[anchor] > 1 {
			anchor += "-" + strconv.Itoa(counts[anchor])
		}
		sections = append(sections, newSection(scope, relPath, anchor, fileTitle, heading.title, metadata, body[heading.start:end]))
	}
	return sections
}

func parseHeading(line string) (int, string, bool) {
	level := 0
	for level < len(line) && level < 6 && line[level] == '#' {
		level++
	}
	if level == 0 || len(line) <= level || line[level] != ' ' {
		return 0, "", false
	}
	title := strings.TrimSpace(strings.TrimRight(strings.TrimSpace(line[level:]), "#"))
	return level, title, title != ""
}

func newSection(scope, relPath, anchor, fileTitle, sectionTitle string, metadata map[string]any, text string) section {
	digest := sha256.Sum256([]byte(scope + "\x00" + relPath + "\x00" + anchor))
	return section{hit: Hit{ID: "sec-" + hex.EncodeToString(digest[:12]), Source: scope, Path: relPath, Section: sectionTitle, Title: fileTitle, Metadata: metadata}, text: text, title: sectionTitle}
}

func scoreSection(item section, query string, tokens []string) int {
	content, title, sectionTitle := strings.ToLower(item.text), strings.ToLower(item.hit.Title), strings.ToLower(item.title)
	metadataJSON, _ := json.Marshal(item.hit.Metadata)
	metadata := strings.ToLower(string(metadataJSON))
	all := tokenize(content + " " + title + " " + sectionTitle + " " + metadata)
	counts := map[string]int{}
	for _, token := range all {
		counts[token]++
	}
	var score int
	for _, token := range tokens {
		if strings.Contains(title, token) {
			score += 500
		}
		if strings.Contains(sectionTitle, token) {
			score += 400
		}
		if strings.Contains(metadata, token) {
			score += 250
		}
		count := counts[token]
		if count > 3 {
			count = 3
		}
		score += count * 100
	}
	if strings.Contains(strings.ToLower(content+" "+title+" "+sectionTitle+" "+metadata), strings.ToLower(strings.TrimSpace(query))) {
		score += 75
	}
	return score
}

func tokenize(text string) []string {
	text = strings.ToLower(text)
	var tokens []string
	var word strings.Builder
	var han []rune
	flushWord := func() {
		if word.Len() > 0 {
			tokens = append(tokens, word.String())
			word.Reset()
		}
	}
	flushHan := func() {
		for _, r := range han {
			tokens = append(tokens, string(r))
		}
		for i := 0; i+1 < len(han); i++ {
			tokens = append(tokens, string(han[i:i+2]))
		}
		han = nil
	}
	for _, r := range text {
		if isHan(r) {
			flushWord()
			han = append(han, r)
			continue
		}
		flushHan()
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			word.WriteRune(r)
		} else {
			flushWord()
		}
	}
	flushWord()
	flushHan()
	return tokens
}

func unique(tokens []string) []string {
	seen := map[string]bool{}
	result := make([]string, 0, len(tokens))
	for _, token := range tokens {
		if !seen[token] {
			seen[token] = true
			result = append(result, token)
		}
	}
	return result
}

func isHan(r rune) bool {
	return (r >= 0x3400 && r <= 0x4dbf) || (r >= 0x4e00 && r <= 0x9fff) || (r >= 0xf900 && r <= 0xfaff) || (r >= 0x20000 && r <= 0x2ebef) || (r >= 0x30000 && r <= 0x3134f)
}

func slug(text string) string {
	var b strings.Builder
	pendingDash := false
	for _, r := range strings.ToLower(text) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if pendingDash && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			pendingDash = false
		} else {
			pendingDash = true
		}
	}
	if b.Len() == 0 {
		return "section"
	}
	return b.String()
}

func compactSnippet(text string) string {
	clean := strings.Join(strings.Fields(text), " ")
	runes := []rune(clean)
	if len(runes) > 220 {
		return string(runes[:217]) + "..."
	}
	return clean
}
