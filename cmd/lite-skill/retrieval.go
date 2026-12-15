package main

import (
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/stancsz/lite-skill/internal/host"
	"github.com/stancsz/lite-skill/internal/learning"
	"github.com/stancsz/lite-skill/internal/search"
)

// Explicit paths win. Bare names must resolve to exactly one package.
func skillRoot(arg string) (string, error) {
	if _, err := os.Lstat(arg); err == nil || !os.IsNotExist(err) || filepath.Base(arg) != arg {
		return arg, err
	}
	if !filepath.IsLocal(arg) || arg == "." {
		return "", errors.New("expected a local skill name or directory")
	}
	dirs := filepath.SplitList(os.Getenv("LITE_SKILL_PATH"))
	if len(dirs) == 0 {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dirs = []string{"skills", filepath.Join(home, ".codex", "skills"), filepath.Join(home, ".claude", "skills"), filepath.Join(home, ".agents", "skills")}
	}
	found := ""
	for _, dir := range dirs {
		root := filepath.Join(dir, arg)
		if _, err := os.Lstat(filepath.Join(root, host.ManifestName)); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return "", err
		}
		if found != "" {
			return "", errors.New("multiple skills match; use an explicit directory")
		}
		found = root
	}
	if found == "" {
		return "", errors.New("skill not found; supply a directory or configure LITE_SKILL_PATH")
	}
	return found, nil
}

func querySkill(root, op, value string, args []string, w io.Writer) error {
	var req search.Request
	flags := flag.NewFlagSet("scope", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&req.Scope.SkillID, "skill", "", "")
	flags.StringVar(&req.Scope.Version, "version", "", "")
	flags.StringVar(&req.Scope.Trigger, "trigger", "", "")
	if op == "show" {
		req.ID = value
		flags.IntVar(&req.Offset, "offset", 0, "")
	} else {
		req.Query = value
	}
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 || strings.TrimSpace(value) == "" {
		return errors.New("expected a query or ID and optional --skill ID --version V --trigger CODE")
	}
	pre, err := host.Check(root, "preflight")
	if err != nil {
		return err
	}
	items, err := search.Retrieve(root, req)
	if err != nil {
		return err
	}
	if _, err = host.Check(root, "complete"); err != nil {
		return err
	}
	if c, ok := w.(*countedOutput); ok {
		c.retrieval = &learning.RetrievalStats{Hits: len(items)}
		for _, item := range items {
			if item.Kind == "experience" {
				c.retrieval.Experiences++
			}
		}
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if op == "run" {
		return enc.Encode(map[string]any{"skill": pre.Name, "preflight": "passed", "completion": "passed", "wiki": items})
	}
	return enc.Encode(items)
}

func retrievalCommand(args []string, w io.Writer) error {
	if len(args) < 2 {
		return errors.New("expected a skill name or directory")
	}
	root, err := skillRoot(args[1])
	if err != nil {
		return err
	}
	if args[0] == "index" {
		if len(args) != 2 {
			return errors.New("index PATH")
		}
		if err = search.BuildIndex(root); err != nil {
			return err
		}
		return printJSON(w, map[string]bool{"indexed": true})
	}
	if len(args) < 3 {
		return errors.New("expected a query or entry ID")
	}
	return querySkill(root, args[0], args[2], args[3:], w)
}
