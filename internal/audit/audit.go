package audit

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

type File struct {
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

type Reference struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Offset int    `json:"offset"`
}

type RepeatedReference struct {
	Target      string      `json:"target"`
	Occurrences []Reference `json:"occurrences"`
}

type Report struct {
	Unindexed  string              `json:"unindexed"`
	Files      []File              `json:"files"`
	TotalBytes int64               `json:"total_bytes"`
	References []Reference         `json:"references"`
	Repeated   []RepeatedReference `json:"repeated_references"`
}

type Snapshot struct {
	Report   Report
	Contents map[string][]byte
	root     string
}

type linkToken struct {
	target string
	offset int
}

var markdownLinkPattern = regexp.MustCompile(`!?\[[^\]\n]*\]\((<[^>\n]+>|[^)\s]+)(?:[ \t]+[^)\n]*)?\)`)

func Scan(root string, observeRead func(string)) (Snapshot, error) {
	rootPath, err := validateRoot(root)
	if err != nil {
		return Snapshot{}, err
	}
	entries := []string{"SKILL.md"}
	if _, exists, err := inspectPath(rootPath, "knowledge/index.md"); err != nil {
		return Snapshot{}, err
	} else if exists {
		entries = append(entries, "knowledge/index.md")
	}
	queue := append([]string(nil), entries...)
	seen := make(map[string]bool)
	contents := make(map[string][]byte)
	references := make([]Reference, 0)
	for len(queue) > 0 {
		relative := queue[0]
		queue = queue[1:]
		if seen[relative] {
			continue
		}
		seen[relative] = true
		data, err := readRegular(rootPath, relative, observeRead)
		if err != nil {
			return Snapshot{}, fmt.Errorf("read indexed file %q: %w", relative, err)
		}
		contents[relative] = data
		for _, token := range markdownLinks(data) {
			target, follow, err := resolveMarkdownTarget(relative, token.target)
			if err != nil {
				return Snapshot{}, fmt.Errorf("unsafe Markdown link in %q at byte %d: %w", relative, token.offset, err)
			}
			if !follow {
				continue
			}
			references = append(references, Reference{Source: relative, Target: target, Offset: token.offset})
			if !seen[target] {
				queue = append(queue, target)
			}
		}
	}
	filePaths := make([]string, 0, len(contents))
	for relative := range contents {
		filePaths = append(filePaths, relative)
	}
	sort.Strings(filePaths)
	sort.Slice(references, func(i, j int) bool {
		if references[i].Source != references[j].Source {
			return references[i].Source < references[j].Source
		}
		if references[i].Offset != references[j].Offset {
			return references[i].Offset < references[j].Offset
		}
		return references[i].Target < references[j].Target
	})
	files := make([]File, 0, len(filePaths))
	var totalBytes int64
	for _, relative := range filePaths {
		data := contents[relative]
		digest := sha256.Sum256(data)
		files = append(files, File{Path: relative, Bytes: int64(len(data)), SHA256: fmt.Sprintf("%x", digest)})
		totalBytes += int64(len(data))
	}
	return Snapshot{Report: Report{Unindexed: "unknown", Files: files, TotalBytes: totalBytes, References: references, Repeated: repeatedReferences(references)}, Contents: contents, root: rootPath}, nil
}

type CompileResult struct {
	Output string
	Files  int
	Bytes  int64
}

func Compile(root, output string, observeRead func(string)) (CompileResult, error) {
	snapshot, err := Scan(root, observeRead)
	if err != nil {
		return CompileResult{}, err
	}
	outputPath, err := filepath.Abs(output)
	if err != nil {
		return CompileResult{}, err
	}
	if pathsOverlap(snapshot.root, outputPath) {
		return CompileResult{}, errors.New("output must not overlap the source skill root")
	}
	parent := filepath.Dir(outputPath)
	if err := rejectSymlinkComponents(parent); err != nil {
		return CompileResult{}, fmt.Errorf("unsafe output parent: %w", err)
	}
	parentInfo, err := os.Stat(parent)
	if err != nil {
		return CompileResult{}, fmt.Errorf("output parent: %w", err)
	}
	if !parentInfo.IsDir() {
		return CompileResult{}, errors.New("output parent is not a directory")
	}
	if _, err := os.Lstat(outputPath); err == nil {
		return CompileResult{}, errors.New("output already exists; refusing to overwrite")
	} else if !errors.Is(err, os.ErrNotExist) {
		return CompileResult{}, fmt.Errorf("inspect output: %w", err)
	}
	stage, err := os.MkdirTemp(parent, ".lite-skill-stage-")
	if err != nil {
		return CompileResult{}, fmt.Errorf("create staging directory: %w", err)
	}
	defer os.RemoveAll(stage)
	for _, file := range snapshot.Report.Files {
		destination := filepath.Join(stage, filepath.FromSlash(file.Path))
		if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
			return CompileResult{}, fmt.Errorf("stage directory %q: %w", file.Path, err)
		}
		if err := os.WriteFile(destination, snapshot.Contents[file.Path], 0o600); err != nil {
			return CompileResult{}, fmt.Errorf("stage file %q: %w", file.Path, err)
		}
	}
	if _, err := os.Lstat(outputPath); err == nil {
		return CompileResult{}, errors.New("output appeared during staging; refusing to overwrite")
	} else if !errors.Is(err, os.ErrNotExist) {
		return CompileResult{}, fmt.Errorf("recheck output: %w", err)
	}
	if err := os.Rename(stage, outputPath); err != nil {
		return CompileResult{}, fmt.Errorf("publish staged index: %w", err)
	}
	return CompileResult{Output: outputPath, Files: len(snapshot.Report.Files), Bytes: snapshot.Report.TotalBytes}, nil
}

type Comparison struct {
	BaselineEntry  int `json:"baseline_entry_bytes"`
	CandidateEntry int `json:"candidate_entry_bytes"`

	BaselineFiles   int      `json:"baseline_files"`
	CandidateFiles  int      `json:"candidate_files"`
	BaselineBytes   int64    `json:"baseline_bytes"`
	CandidateBytes  int64    `json:"candidate_bytes"`
	DeltaBytes      int64    `json:"candidate_minus_baseline_bytes"`
	Fidelity        bool     `json:"fidelity"`
	FidelityBasis   string   `json:"fidelity_basis"`
	MismatchedPaths []string `json:"mismatched_paths"`
}

func Compare(baseline, candidate string, observeRead func(string)) (Comparison, error) {
	base, err := Scan(baseline, observeRead)
	if err != nil {
		return Comparison{}, fmt.Errorf("baseline: %w", err)
	}
	current, err := Scan(candidate, observeRead)
	if err != nil {
		return Comparison{}, fmt.Errorf("candidate: %w", err)
	}
	allPaths := make(map[string]bool, len(base.Contents)+len(current.Contents))
	for name := range base.Contents {
		allPaths[name] = true
	}
	for name := range current.Contents {
		allPaths[name] = true
	}
	mismatches := make([]string, 0)
	for name := range allPaths {
		baseData, baseExists := base.Contents[name]
		currentData, currentExists := current.Contents[name]
		if !baseExists || !currentExists || !bytes.Equal(baseData, currentData) {
			mismatches = append(mismatches, name)
		}
	}
	sort.Strings(mismatches)
	return Comparison{
		BaselineFiles: len(base.Report.Files), CandidateFiles: len(current.Report.Files),
		BaselineEntry: len(base.Contents["SKILL.md"]), CandidateEntry: len(current.Contents["SKILL.md"]), BaselineBytes: base.Report.TotalBytes, CandidateBytes: current.Report.TotalBytes,
		DeltaBytes:      current.Report.TotalBytes - base.Report.TotalBytes,
		Fidelity:        len(mismatches) == 0,
		FidelityBasis:   "exact bytes for each relative path in the indexed Markdown closure; not semantic equivalence",
		MismatchedPaths: mismatches,
	}, nil
}

func validateRoot(root string) (string, error) {
	if strings.TrimSpace(root) == "" {
		return "", errors.New("skill root must be non-empty")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	if isNetworkPath(abs) {
		return "", errors.New("network paths are not allowed")
	}
	if err := rejectSymlinkComponents(abs); err != nil {
		return "", fmt.Errorf("unsafe skill root: %w", err)
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return "", fmt.Errorf("skill root: %w", err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("skill root must be a real directory")
	}
	return filepath.Clean(abs), nil
}

func isNetworkPath(value string) bool {
	return (runtime.GOOS == "windows" && strings.HasPrefix(value, `\\`)) || strings.HasPrefix(value, "//")
}

func rejectSymlinkComponents(absolute string) error {
	clean := filepath.Clean(absolute)
	if isNetworkPath(clean) {
		return errors.New("network paths are not allowed")
	}
	volume := filepath.VolumeName(clean)
	remainder := strings.TrimPrefix(clean, volume)
	separator := string(os.PathSeparator)
	current := volume + separator
	remainder = strings.TrimLeft(remainder, `/\\`)
	if volume == "" {
		current = separator
	}
	parts := strings.FieldsFunc(remainder, func(r rune) bool { return r == '/' || r == '\\' })
	for _, part := range parts {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink component %q is not allowed", part)
		}
	}
	return nil
}

func inspectPath(root, relative string) (os.FileInfo, bool, error) {
	clean := filepath.Clean(filepath.FromSlash(relative))
	if filepath.IsAbs(clean) || clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
		return nil, false, errors.New("path must stay beneath the skill root")
	}
	parts := strings.Split(clean, string(os.PathSeparator))
	current := root
	for index, part := range parts {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, false, fmt.Errorf("symlink component %q is not allowed", part)
		}
		if index < len(parts)-1 && !info.IsDir() {
			return nil, false, fmt.Errorf("%q is not a directory", part)
		}
		if index == len(parts)-1 {
			return info, true, nil
		}
	}
	return nil, false, nil
}

func readRegular(root, relative string, observe func(string)) ([]byte, error) {
	info, exists, err := inspectPath(root, relative)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, os.ErrNotExist
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("indexed path is not a regular file")
	}
	if observe != nil {
		observe(relative)
	}
	file, err := os.Open(filepath.Join(root, filepath.FromSlash(relative)))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	openedInfo, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, openedInfo) || !openedInfo.Mode().IsRegular() {
		return nil, errors.New("file changed during safe open")
	}
	return io.ReadAll(file)
}

func resolveMarkdownTarget(source, raw string) (string, bool, error) {
	target := strings.TrimSpace(raw)
	target = strings.TrimPrefix(strings.TrimSuffix(target, ">"), "<")
	if target == "" {
		return "", false, nil
	}
	parsed, err := url.Parse(target)
	if err != nil {
		return "", false, err
	}
	if parsed.Scheme == "file" {
		return "", false, errors.New("file URL links are not allowed")
	}
	if parsed.Scheme != "" || parsed.Host != "" {
		if isDriveAbsolute(target) && strings.EqualFold(path.Ext(parsed.Path), ".md") {
			return "", false, errors.New("absolute file links are not allowed")
		}
		return "", false, nil
	}
	if parsed.Path == "" || !strings.EqualFold(path.Ext(parsed.Path), ".md") {
		return "", false, nil
	}
	if strings.HasPrefix(parsed.Path, "/") || filepath.IsAbs(filepath.FromSlash(parsed.Path)) {
		return "", false, errors.New("absolute file links are not allowed")
	}
	base := filepath.Dir(filepath.FromSlash(source))
	candidate := filepath.Clean(filepath.Join(base, filepath.FromSlash(parsed.Path)))
	if candidate == ".." || strings.HasPrefix(candidate, ".."+string(os.PathSeparator)) || filepath.IsAbs(candidate) {
		return "", false, errors.New("link escapes the skill root")
	}
	return filepath.ToSlash(candidate), true, nil
}

func isDriveAbsolute(value string) bool {
	return len(value) >= 3 && ((value[0] >= 'A' && value[0] <= 'Z') || (value[0] >= 'a' && value[0] <= 'z')) && value[1] == ':' && (value[2] == '/' || value[2] == '\\')
}

func markdownLinks(content []byte) []linkToken {
	result := make([]linkToken, 0)
	offset := 0
	var fenceMarker byte
	fenceLength := 0
	for offset < len(content) {
		end := bytes.IndexByte(content[offset:], '\n')
		lineEnd := len(content)
		if end >= 0 {
			lineEnd = offset + end
		}
		line := content[offset:lineEnd]
		next := lineEnd
		if next < len(content) {
			next++
		}
		marker, count, isFence := fence(line)
		if fenceMarker == 0 && isFence {
			fenceMarker, fenceLength = marker, count
			offset = next
			continue
		}
		if fenceMarker != 0 {
			if isFence && marker == fenceMarker && count >= fenceLength && len(bytes.TrimSpace(line[count:])) == 0 {
				fenceMarker, fenceLength = 0, 0
			}
			offset = next
			continue
		}
		visible := append([]byte(nil), line...)
		maskInlineCode(visible)
		for _, match := range markdownLinkPattern.FindAllSubmatchIndex(visible, -1) {
			result = append(result, linkToken{target: string(visible[match[2]:match[3]]), offset: offset + match[2]})
		}
		offset = next
	}
	return result
}

func fence(line []byte) (byte, int, bool) {
	trimmed := bytes.TrimLeft(line, " \t")
	if len(trimmed) == 0 || (trimmed[0] != '`' && trimmed[0] != '~') {
		return 0, 0, false
	}
	marker := trimmed[0]
	count := 0
	for count < len(trimmed) && trimmed[count] == marker {
		count++
	}
	return marker, count, count >= 3
}

func maskInlineCode(line []byte) {
	for index := 0; index < len(line); {
		if line[index] != '`' {
			index++
			continue
		}
		openEnd := index
		for openEnd < len(line) && line[openEnd] == '`' {
			openEnd++
		}
		length := openEnd - index
		_, closeEnd := matchingBackticks(line, openEnd, length)
		if closeEnd < 0 {
			index = openEnd
			continue
		}
		for cursor := index; cursor < closeEnd; cursor++ {
			line[cursor] = ' '
		}
		index = closeEnd
	}
}

func matchingBackticks(line []byte, start, length int) (int, int) {
	for index := start; index < len(line); {
		if line[index] != '`' {
			index++
			continue
		}
		end := index
		for end < len(line) && line[end] == '`' {
			end++
		}
		if end-index == length {
			return index, end
		}
		index = end
	}
	return -1, -1
}

func repeatedReferences(references []Reference) []RepeatedReference {
	byTarget := make(map[string][]Reference)
	for _, reference := range references {
		byTarget[reference.Target] = append(byTarget[reference.Target], reference)
	}
	targets := make([]string, 0, len(byTarget))
	for target, occurrences := range byTarget {
		if len(occurrences) > 1 {
			targets = append(targets, target)
		}
	}
	sort.Strings(targets)
	result := make([]RepeatedReference, 0, len(targets))
	for _, target := range targets {
		result = append(result, RepeatedReference{Target: target, Occurrences: append([]Reference(nil), byTarget[target]...)})
	}
	return result
}

func pathsOverlap(first, second string) bool {
	return pathWithin(first, second) || pathWithin(second, first)
}

func pathWithin(base, candidate string) bool {
	relative, err := filepath.Rel(base, candidate)
	if err != nil {
		return false
	}
	return relative == "." || (relative != ".." && !strings.HasPrefix(relative, ".."+string(os.PathSeparator)))
}
