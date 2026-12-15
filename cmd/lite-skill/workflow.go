package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/stancsz/lite-skill/internal/host"
	"github.com/stancsz/lite-skill/internal/search"
	"gopkg.in/yaml.v3"
)

// The author explicitly approves a new manifest after reviewing edits. An
// installation never recomputes the expected digests of the package it checks.
func packageCommand(args []string, w io.Writer) error {
	if len(args) < 2 {
		return errors.New("expected a skill directory")
	}
	root := args[1]
	switch args[0] {
	case "install":
		if len(args) != 4 || args[2] != "--out" {
			return errors.New("install PATH --out NEW_DIRECTORY")
		}
		_, m, e := host.LoadManifest(root)
		if e != nil {
			return e
		}
		if _, e = host.Check(root, "inspect"); e != nil {
			return e
		}
		for _, action := range []string{"preflight", "complete"} {
			if _, e = host.Check(root, action); e != nil {
				return e
			}
		}
		target, e := filepath.Abs(args[3])
		if e != nil {
			return e
		}
		source, e := filepath.Abs(root)
		if e != nil {
			return e
		}
		if pathsOverlap(source, target) {
			return errors.New("installation must be separate from source")
		}
		if e = ensureSafeParent(filepath.Dir(target)); e != nil {
			return e
		}
		if _, err := os.Lstat(target); !os.IsNotExist(err) {
			return errors.New("install destination must be new")
		}
		stage, e := os.MkdirTemp(filepath.Dir(target), ".install-")
		if e != nil {
			return e
		}
		defer os.RemoveAll(stage)
		dir, e := os.OpenRoot(root)
		if e != nil {
			return e
		}
		defer dir.Close()
		for _, name := range append(m.Files, "lite-skill.yaml") {
			if name != "lite-skill.yaml" && !strings.HasSuffix(name, ".md") && !strings.HasSuffix(name, ".json") {
				return fmt.Errorf("unsupported installed data file %q", name)
			}
			data, e := dir.ReadFile(name)
			if e != nil {
				return e
			}
			dest := filepath.Join(stage, name)
			if e = os.MkdirAll(filepath.Dir(dest), 0700); e != nil {
				return e
			}
			if e = writeNewFile(dest, data); e != nil {
				return e
			}
		}
		if _, e = inspectSkill(stage); e != nil {
			return e
		}
		for _, action := range []string{"preflight", "complete"} {
			if _, e = host.Check(stage, action); e != nil {
				return e
			}
		}
		if e = os.Rename(stage, target); e != nil {
			return e
		}
		return printJSON(w, map[string]any{"installed": m.Name, "files": len(m.Files) + 1})
	case "lock":
		if len(args) != 3 || args[2] != "--reviewed" {
			return errors.New("lock PATH --reviewed after reviewing all changes")
		}
		abs, m, e := host.LoadManifest(root)
		if e != nil {
			return e
		}
		if _, e = host.Check(abs, "inspect"); e != nil {
			return e
		}
		if e = refreshHashes(abs, &m); e != nil {
			return e
		}
		return printJSON(w, map[string]any{"locked": m.Name})
	case "run":
		if len(args) != 2 && (len(args) != 4 || (args[2] != "--evidence" && args[2] != "--query")) {
			return errors.New("run PATH [--evidence ID | --query TERMS]")
		}
		pre, e := host.Check(root, "preflight")
		if e != nil {
			return e
		}
		packet := map[string]any{"skill": pre.Name, "preflight": "passed"}
		if len(args) == 4 && args[2] == "--query" {
			hits, err := search.SearchLocal(filepath.Join(root, "knowledge"), "skill", args[3])
			if err != nil {
				return err
			}
			snippets := []map[string]string{}
			for _, hit := range hits {
				snippets = append(snippets, map[string]string{"id": hit.ID, "path": hit.Path, "snippet": hit.Snippet})
				if len(snippets) == 3 {
					break
				}
			}
			packet["wiki"] = snippets
		} else if len(args) == 4 {
			text, e := host.ShowEvidence(root, args[3])
			if e != nil {
				return e
			}
			if len(text) > 2048 {
				return errors.New("evidence exceeds 2048 bytes, narrow the named range")
			}
			packet["evidence"] = text
		}
		if _, e = host.Check(root, "complete"); e != nil {
			return e
		}
		packet["completion"] = "passed"
		return printJSON(w, packet)
	}
	return errors.New("unsupported workflow")
}

func refreshHashes(root string, m *host.Manifest) error {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer dir.Close()
	for _, phase := range []host.PhaseRules{m.Preflight, m.Completion} {
		for _, p := range phase.RequiredFiles {
			b, err := dir.ReadFile(p)
			if err != nil {
				return err
			}
			phase.SHA256[p] = fmt.Sprintf("%x", sha256.Sum256(b))
		}
	}
	data, err := yaml.Marshal(m)
	if err != nil {
		return err
	}
	file := filepath.Join(root, host.ManifestName)
	old, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	if bytes.Equal(data, old) {
		return nil
	}
	tmp, err := os.CreateTemp(root, ".lock-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), file)
}
