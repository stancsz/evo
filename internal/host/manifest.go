package host

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	ManifestName         = "lite-skill.yaml"
	maxManifestBytes     = 1 << 20
	maxDeclaredFiles     = 256
	maxFileBytes         = 8 << 20
	maxDeclaredFileBytes = 64 << 20
)

type Manifest struct {
	Version    int        `yaml:"version"`
	Name       string     `yaml:"name"`
	Files      []string   `yaml:"files"`
	Preflight  PhaseRules `yaml:"preflight"`
	Completion PhaseRules `yaml:"completion"`
	Evidence   []Evidence `yaml:"evidence"`
}

type PhaseRules struct {
	RequiredFiles []string          `yaml:"required_files"`
	SHA256        map[string]string `yaml:"sha256"`
}

type Evidence struct {
	ID        string `yaml:"id"`
	Path      string `yaml:"path"`
	StartLine int    `yaml:"start_line"`
	EndLine   int    `yaml:"end_line"`
}

type CheckResult struct {
	Action string `json:"action"`
	Name   string `json:"name"`
	Files  int    `json:"files"`
	Passed bool   `json:"passed"`
}

func LoadManifest(root string) (string, Manifest, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", Manifest{}, err
	}
	rootInfo, err := os.Lstat(absRoot)
	if err != nil {
		return "", Manifest{}, fmt.Errorf("project root: %w", err)
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 || !rootInfo.IsDir() {
		return "", Manifest{}, errors.New("project root must be a real directory, not a symlink")
	}
	data, err := readRegularNoSymlink(absRoot, ManifestName, maxManifestBytes)
	if err != nil {
		return "", Manifest{}, fmt.Errorf("read %s: %w", ManifestName, err)
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	var manifest Manifest
	if err := decoder.Decode(&manifest); err != nil {
		return "", Manifest{}, fmt.Errorf("parse %s: %w", ManifestName, err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return "", Manifest{}, errors.New("manifest must contain exactly one YAML document")
		}
		return "", Manifest{}, fmt.Errorf("parse trailing YAML document: %w", err)
	}
	if err := validateManifest(manifest); err != nil {
		return "", Manifest{}, err
	}
	return absRoot, manifest, nil
}

func validateManifest(manifest Manifest) error {
	if manifest.Version != 1 {
		return fmt.Errorf("unsupported manifest version %d; expected 1", manifest.Version)
	}
	if strings.TrimSpace(manifest.Name) == "" || len(manifest.Name) > 120 {
		return errors.New("manifest name is required and must be at most 120 characters")
	}
	files, err := uniquePaths(manifest.Files, "files")
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return errors.New("manifest files is mandatory and cannot be empty")
	}
	if len(files) > maxDeclaredFiles {
		return fmt.Errorf("manifest files exceeds limit of %d", maxDeclaredFiles)
	}
	if err := validatePhase("preflight", manifest.Preflight, files); err != nil {
		return err
	}
	if err := validatePhase("completion", manifest.Completion, files); err != nil {
		return err
	}
	evidenceIDs := make(map[string]struct{}, len(manifest.Evidence))
	for _, item := range manifest.Evidence {
		if item.ID == "" || len(item.ID) > 80 || strings.ContainsAny(item.ID, " \t\r\n") {
			return errors.New("evidence IDs must be non-empty, whitespace-free, and at most 80 characters")
		}
		if _, exists := evidenceIDs[item.ID]; exists {
			return fmt.Errorf("duplicate evidence ID %q", item.ID)
		}
		evidenceIDs[item.ID] = struct{}{}
		if err := validatePath(item.Path); err != nil {
			return fmt.Errorf("evidence %q path: %w", item.ID, err)
		}
		if _, ok := files[item.Path]; !ok {
			return fmt.Errorf("evidence %q path %q must be listed in files", item.ID, item.Path)
		}
		if item.StartLine < 1 || item.EndLine < item.StartLine || item.EndLine-item.StartLine+1 > 200 {
			return fmt.Errorf("evidence %q line range must be 1..200 lines", item.ID)
		}
	}
	return nil
}

func validatePhase(name string, phase PhaseRules, files map[string]struct{}) error {
	paths, err := uniquePaths(phase.RequiredFiles, name+".required_files")
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return fmt.Errorf("%s.required_files is mandatory and cannot be empty", name)
	}
	if len(phase.SHA256) == 0 {
		return fmt.Errorf("%s.sha256 is mandatory and cannot be empty", name)
	}
	for pathName := range paths {
		if _, ok := files[pathName]; !ok {
			return fmt.Errorf("%s required file %q must be listed in files", name, pathName)
		}
		if _, ok := phase.SHA256[pathName]; !ok {
			return fmt.Errorf("%s required file %q must have a SHA-256 hash", name, pathName)
		}
	}
	for pathName, digest := range phase.SHA256 {
		if err := validatePath(pathName); err != nil {
			return fmt.Errorf("%s.sha256 path: %w", name, err)
		}
		if _, ok := paths[pathName]; !ok {
			return fmt.Errorf("%s hash for %q requires that file in required_files", name, pathName)
		}
		decoded, err := hex.DecodeString(digest)
		if err != nil || len(decoded) != sha256.Size || strings.ToLower(digest) != digest {
			return fmt.Errorf("%s hash for %q must be a lowercase SHA-256 hex digest", name, pathName)
		}
	}
	return nil
}

func uniquePaths(values []string, label string) (map[string]struct{}, error) {
	result := make(map[string]struct{}, len(values))
	for _, value := range values {
		if err := validatePath(value); err != nil {
			return nil, fmt.Errorf("%s: %w", label, err)
		}
		if _, exists := result[value]; exists {
			return nil, fmt.Errorf("%s contains duplicate path %q", label, value)
		}
		result[value] = struct{}{}
	}
	return result, nil
}

func validatePath(value string) error {
	if value == "" || strings.Contains(value, "\\") || filepath.IsAbs(value) || path.IsAbs(value) || !filepath.IsLocal(filepath.FromSlash(value)) || !fs.ValidPath(value) || value == "." {
		return fmt.Errorf("%q must be a clean relative slash-separated path", value)
	}
	for _, part := range strings.Split(value, "/") {
		if part == "" || part == "." || part == ".." {
			return fmt.Errorf("%q must not contain empty, dot, or parent path segments", value)
		}
	}
	return nil
}

func Check(root, action string) (CheckResult, error) {
	absRoot, manifest, err := LoadManifest(root)
	if err != nil {
		return CheckResult{}, err
	}
	result := CheckResult{Action: action, Name: manifest.Name, Files: len(manifest.Files), Passed: true}
	if action == "inspect" {
		var totalBytes int64
		for _, name := range manifest.Files {
			data, err := readRegularNoSymlink(absRoot, name, maxFileBytes)
			if err != nil {
				return CheckResult{}, fmt.Errorf("declared file %q: %w", name, err)
			}
			totalBytes += int64(len(data))
			if totalBytes > maxDeclaredFileBytes {
				return CheckResult{}, fmt.Errorf("declared files exceed total limit of %d bytes", maxDeclaredFileBytes)
			}
		}
	}
	var phase PhaseRules
	switch action {
	case "inspect":
		return result, nil
	case "preflight":
		phase = manifest.Preflight
	case "complete":
		phase = manifest.Completion
	default:
		return CheckResult{}, fmt.Errorf("unknown action %q; use inspect, preflight, or complete", action)
	}
	for _, name := range phase.RequiredFiles {
		data, err := readRegularNoSymlink(absRoot, name, maxFileBytes)
		if err != nil {
			return CheckResult{}, fmt.Errorf("required file %q: %w", name, err)
		}
		if expected, ok := phase.SHA256[name]; ok {
			sum := sha256.Sum256(data)
			actual := hex.EncodeToString(sum[:])
			if actual != expected {
				return CheckResult{}, fmt.Errorf("required file %q hash mismatch: expected %s, got %s", name, expected, actual)
			}
		}
	}
	return result, nil
}

// ReadDeclared reads one local document with the same limits as evidence.
func (m Manifest) ReadDeclared(root, name string) ([]byte, error) {
	for _, f := range m.Files {
		if f == name {
			return readRegularNoSymlink(root, name, 1<<20)
		}
	}
	return nil, errors.New("undeclared document")
}

func readRegularNoSymlink(root, relative string, maxBytes int64) ([]byte, error) {
	if err := validatePath(relative); err != nil {
		return nil, err
	}
	current := root
	parts := strings.Split(relative, "/")
	for index, part := range parts {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("symlink is not allowed: %s", relative)
		}
		if index < len(parts)-1 && !info.IsDir() {
			return nil, fmt.Errorf("path component is not a directory: %s", part)
		}
		if index == len(parts)-1 && !info.Mode().IsRegular() {
			return nil, fmt.Errorf("not a regular file: %s", relative)
		}
	}
	file, err := os.Open(current)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("file exceeds %d byte limit", maxBytes)
	}
	return data, nil
}
