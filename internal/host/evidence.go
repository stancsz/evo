package host

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"strings"
)

const MaxEvidenceLines = 200

func ShowEvidence(root, id string) (string, error) {
	absRoot, manifest, err := LoadManifest(root)
	if err != nil {
		return "", err
	}
	for _, item := range manifest.Evidence {
		if item.ID != id {
			continue
		}
		data, err := readRegularNoSymlink(absRoot, item.Path, 1<<20)
		if err != nil {
			return "", err
		}
		lines := readLines(data, item.EndLine)
		if item.StartLine > len(lines) {
			return "", fmt.Errorf("evidence %q starts after end of file", id)
		}
		if item.EndLine > len(lines) {
			return "", fmt.Errorf("evidence %q ends after end of file", id)
		}
		var output strings.Builder
		for line := item.StartLine; line <= item.EndLine; line++ {
			fmt.Fprintf(&output, "%d: %s\n", line, lines[line-1])
		}
		return output.String(), nil
	}
	return "", fmt.Errorf("evidence ID %q not found", id)
}

func ReadFileLines(root, relative string, start, end int) (string, error) {
	if start < 1 || end < start || end-start+1 > MaxEvidenceLines {
		return "", errors.New("line range must be 1..200 lines")
	}
	absRoot, manifest, err := LoadManifest(root)
	if err != nil {
		return "", err
	}
	if !listedFile(manifest, relative) {
		return "", errors.New("file is not declared in lite-skill.yaml")
	}
	data, err := readRegularNoSymlink(absRoot, relative, 1<<20)
	if err != nil {
		return "", err
	}
	lines := readLines(data, end)
	if start > len(lines) || end > len(lines) {
		return "", errors.New("requested line range exceeds file length")
	}
	var output strings.Builder
	for line := start; line <= end; line++ {
		fmt.Fprintf(&output, "%d: %s\n", line, lines[line-1])
	}
	return output.String(), nil
}

func listedFile(manifest Manifest, relative string) bool {
	for _, name := range manifest.Files {
		if name == relative {
			return true
		}
	}
	return false
}

func readLines(data []byte, limit int) []string {
	reader := bufio.NewReader(bytes.NewReader(data))
	var lines []string
	for len(lines) < limit {
		line, err := reader.ReadString('\n')
		if len(line) > 0 {
			lines = append(lines, strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r"))
		}
		if err != nil {
			break
		}
	}
	return lines
}
