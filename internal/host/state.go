package host

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const stateVersion = 1

var stateIDPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)

type Snapshot struct {
	Version   int               `json:"version"`
	UpdatedAt time.Time         `json:"updated_at"`
	Files     map[string]string `json:"files"`
}

type Delta struct {
	Added   []string `json:"added"`
	Changed []string `json:"changed"`
	Removed []string `json:"removed"`
}

type ContextResult struct {
	Delta    Delta    `json:"delta"`
	Snapshot Snapshot `json:"snapshot"`
}

func RefreshContext(root, cache string) (ContextResult, error) {
	absRoot, manifest, err := LoadManifest(root)
	if err != nil {
		return ContextResult{}, err
	}
	current, err := currentSnapshot(absRoot, manifest)
	if err != nil {
		return ContextResult{}, err
	}
	stateDir, err := resolveStateDir(absRoot, cache)
	if err != nil {
		return ContextResult{}, err
	}
	if err := ensureDirNoSymlinks(stateDir); err != nil {
		return ContextResult{}, err
	}
	old, err := readSnapshot(stateDir, "latest.json", true)
	if err != nil {
		return ContextResult{}, err
	}
	result := ContextResult{Delta: diffSnapshots(old, current), Snapshot: current}
	if err := writeJSONAtomic(stateDir, "latest.json", current, true); err != nil {
		return ContextResult{}, err
	}
	return result, nil
}

func SaveCheckpoint(root, cache, id string) (Snapshot, error) {
	if !stateIDPattern.MatchString(id) {
		return Snapshot{}, errors.New("checkpoint ID must use 1-64 letters, digits, underscores, or hyphens")
	}
	absRoot, manifest, err := LoadManifest(root)
	if err != nil {
		return Snapshot{}, err
	}
	current, err := currentSnapshot(absRoot, manifest)
	if err != nil {
		return Snapshot{}, err
	}
	stateDir, err := resolveStateDir(absRoot, cache)
	if err != nil {
		return Snapshot{}, err
	}
	checkpointDir := filepath.Join(stateDir, "checkpoints")
	if err := ensureDirNoSymlinks(checkpointDir); err != nil {
		return Snapshot{}, err
	}
	if _, err := os.Lstat(filepath.Join(checkpointDir, id+".json")); err == nil {
		return Snapshot{}, fmt.Errorf("checkpoint %q already exists", id)
	} else if !errors.Is(err, os.ErrNotExist) {
		return Snapshot{}, err
	}
	if err := writeJSONAtomic(checkpointDir, id+".json", current, false); err != nil {
		return Snapshot{}, err
	}
	return current, nil
}

func ResumeCheckpoint(root, cache, id string) (Delta, error) {
	if !stateIDPattern.MatchString(id) {
		return Delta{}, errors.New("checkpoint ID must use 1-64 letters, digits, underscores, or hyphens")
	}
	absRoot, manifest, err := LoadManifest(root)
	if err != nil {
		return Delta{}, err
	}
	current, err := currentSnapshot(absRoot, manifest)
	if err != nil {
		return Delta{}, err
	}
	stateDir, err := resolveStateDir(absRoot, cache)
	if err != nil {
		return Delta{}, err
	}
	checkpointDir := filepath.Join(stateDir, "checkpoints")
	if err := ensureExistingDirNoSymlinks(checkpointDir); err != nil {
		return Delta{}, err
	}
	checkpoint, err := readSnapshot(checkpointDir, id+".json", false)
	if err != nil {
		return Delta{}, err
	}
	return diffSnapshots(checkpoint, current), nil
}

func currentSnapshot(root string, manifest Manifest) (Snapshot, error) {
	files := make(map[string]string, len(manifest.Files))
	var totalBytes int64
	for _, name := range manifest.Files {
		data, err := readRegularNoSymlink(root, name, maxFileBytes)
		if err != nil {
			return Snapshot{}, fmt.Errorf("snapshot file %q: %w", name, err)
		}
		totalBytes += int64(len(data))
		if totalBytes > maxDeclaredFileBytes {
			return Snapshot{}, fmt.Errorf("snapshot files exceed total limit of %d bytes", maxDeclaredFileBytes)
		}
		sum := sha256.Sum256(data)
		files[name] = hex.EncodeToString(sum[:])
	}
	return Snapshot{Version: stateVersion, UpdatedAt: time.Now().UTC(), Files: files}, nil
}

func diffSnapshots(old, current Snapshot) Delta {
	var result Delta
	for name, digest := range current.Files {
		previous, ok := old.Files[name]
		if !ok {
			result.Added = append(result.Added, name)
		} else if previous != digest {
			result.Changed = append(result.Changed, name)
		}
	}
	for name := range old.Files {
		if _, ok := current.Files[name]; !ok {
			result.Removed = append(result.Removed, name)
		}
	}
	sort.Strings(result.Added)
	sort.Strings(result.Changed)
	sort.Strings(result.Removed)
	return result
}

func resolveStateDir(root, cache string) (string, error) {
	if cache == "" {
		return filepath.Join(root, ".lite-skill", "state"), nil
	}
	if !filepath.IsAbs(cache) {
		return "", errors.New("--cache must be an explicit absolute path")
	}
	return filepath.Join(filepath.Clean(cache), fmt.Sprintf("%x", sha256.Sum256([]byte(root)))), nil
}

func ensureDirNoSymlinks(target string) error {
	abs, err := filepath.Abs(target)
	if err != nil {
		return err
	}
	root := filepath.VolumeName(abs) + string(os.PathSeparator)
	remainder := strings.TrimLeft(abs[len(root):], string(os.PathSeparator))
	current := root
	for _, part := range strings.Split(remainder, string(os.PathSeparator)) {
		if part == "" {
			continue
		}
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if errors.Is(err, os.ErrNotExist) {
			if err := os.Mkdir(current, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
				return err
			}
			info, err = os.Lstat(current)
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return fmt.Errorf("state path component must be a real directory: %s", current)
		}
	}
	return nil
}

func ensureExistingDirNoSymlinks(target string) error {
	abs, err := filepath.Abs(target)
	if err != nil {
		return err
	}
	root := filepath.VolumeName(abs) + string(os.PathSeparator)
	remainder := strings.TrimLeft(abs[len(root):], string(os.PathSeparator))
	current := root
	for _, part := range strings.Split(remainder, string(os.PathSeparator)) {
		if part == "" {
			continue
		}
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return fmt.Errorf("state path component must be a real directory: %s", current)
		}
	}
	return nil
}

func readSnapshot(dir, name string, missingOK bool) (Snapshot, error) {
	data, err := readRegularNoSymlink(dir, name, 1<<20)
	if errors.Is(err, os.ErrNotExist) && missingOK {
		return Snapshot{Version: stateVersion, Files: map[string]string{}}, nil
	}
	if err != nil {
		return Snapshot{}, err
	}
	var snapshot Snapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return Snapshot{}, fmt.Errorf("decode state: %w", err)
	}
	if snapshot.Version != stateVersion || snapshot.Files == nil {
		return Snapshot{}, errors.New("unsupported or malformed state snapshot")
	}
	return snapshot, nil
}

func writeJSONAtomic(dir, name string, value any, replace bool) error {
	if err := validatePath(name); err != nil {
		return err
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	target := filepath.Join(dir, filepath.FromSlash(name))
	if !replace {
		if _, err := os.Lstat(target); err == nil {
			return fmt.Errorf("refusing to overwrite state file %s", target)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	temporary, err := os.CreateTemp(dir, ".lite-skill-*.tmp")
	if err != nil {
		return err
	}
	temporaryName := temporary.Name()
	defer os.Remove(temporaryName)
	if _, err := temporary.Write(data); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if replace {
		if info, err := os.Lstat(target); err == nil && (info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular()) {
			return errors.New("existing state target must be a regular non-symlink file")
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := os.Rename(temporaryName, target); err != nil {
		return err
	}
	return nil
}
