package transfer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

type ManifestCheck func(root string) error

// Installation inspection runs only for doctor, never in a simulation.
func installation(d *Diagnosis, check ManifestCheck) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		d.add("binary", "", "", "Unknown executable", "Verify PATH and binary checksums.")
	}
	d.Binary = exe
	d.Schema = 2
	for _, host := range []string{".codex", ".claude"} {
		root := filepath.Join(home, host)
		file := "settings.json"
		if host == ".codex" {
			file = "hooks.json"
			if h := os.Getenv("CODEX_HOME"); h != "" {
				root = h
			}
		}
		if _, e := os.Stat(root); e != nil {
			continue
		}
		skill := filepath.Join(root, "skills", "lite-skill")
		if e := check(skill); e != nil {
			d.add("manifest", skill, "", "Missing or mismatched "+host+" skill", "Compare manifest and reviewed backup before reinstall.")
		}
		b, e := os.ReadFile(filepath.Join(root, file))
		var cfg struct {
			Hooks map[string][]struct{ Hooks []struct{ Command string } }
		}
		if e != nil || json.Unmarshal(b, &cfg) != nil {
			d.add("config", root, "", "Unreadable "+host+" hooks", "Inspect host settings without printing secrets.")
			continue
		}
		for _, event := range []string{"Stop", "SubagentStop"} {
			count := 0
			for _, group := range cfg.Hooks[event] {
				for _, hook := range group.Hooks {
					if strings.HasSuffix(hook.Command, " transfer-observe") {
						target := strings.Trim(strings.TrimSuffix(hook.Command, " transfer-observe"), "\"")
						if _, e := os.Stat(target); e == nil && filepath.IsAbs(target) {
							count++
						}
					}
				}
			}
			if count != 1 {
				d.add("observer", root+event, "", host+" "+event+" observer missing or duplicated", "Preview teaching_hooks.py. Preserve unrelated hooks.")
			}
		}
	}
}
