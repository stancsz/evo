package episodes

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// Inspect registrations as data. Do not launch configured commands or infer trust.
func diagnostics(counts map[string]int) []string {
	var issues []string
	if counts["SessionStart"] == 0 {
		issues = append(issues, "no observed startup; check hook trust and start a new session")
	}
	if counts["SessionStart"] > 0 && counts["UserPromptSubmit"] == 0 {
		issues = append(issues, "no prompt observed")
	}
	if counts["missing_turn"] != 0 {
		issues = append(issues, "missing turn identifiers")
	}
	h := os.Getenv("CODEX_HOME")
	if h == "" {
		home, e := os.UserHomeDir()
		if e != nil {
			return append(issues, "cannot locate Codex home")
		}
		h = filepath.Join(home, ".codex")
	}
	data, e := os.ReadFile(filepath.Join(h, "hooks.json"))
	var cfg struct {
		Hooks map[string][]struct{ Hooks []struct{ Command string } }
	}
	if e != nil || json.Unmarshal(data, &cfg) != nil {
		return append(issues, "cannot read Codex hook registrations")
	}
	self, e := os.Executable()
	if e != nil {
		return append(issues, "cannot identify CLI")
	}
	exe, e := os.ReadFile(self)
	if e != nil {
		return append(issues, "cannot read CLI")
	}
	checked := map[string]bool{}
	for _, event := range []string{"SessionStart", "UserPromptSubmit", "SubagentStart", "SubagentStop", "PostToolUse", "Stop", "Interrupt"} {
		n := 0
		for _, group := range cfg.Hooks[event] {
			for _, entry := range group.Hooks {
				path, ok := strings.CutSuffix(entry.Command, " collect observe")
				if !ok {
					continue
				}
				n++
				path = strings.Trim(path, "\"")
				if checked[path] {
					continue
				}
				checked[path] = true
				if !filepath.IsAbs(path) || strings.HasPrefix(path, "\\\\") || strings.HasPrefix(path, "//") {
					issues = append(issues, "unsupported observer path")
					continue
				}
				info, e := os.Lstat(path)
				if e != nil || !info.Mode().IsRegular() || info.Size() != int64(len(exe)) {
					issues = append(issues, "observer missing or different build")
					continue
				}
				b, e := os.ReadFile(path)
				if e != nil || digest(string(b)) != digest(string(exe)) {
					issues = append(issues, "observer build differs from CLI")
				}
			}
		}
		if n != 1 {
			issues = append(issues, "expected one registration for "+event)
		}
	}
	return issues
}
