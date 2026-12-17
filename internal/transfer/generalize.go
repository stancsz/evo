package transfer

import (
	"database/sql"
	"encoding/json"
	"strings"
)

// Challenge is supplied only by the host. Students see just the public brief.
type Challenge struct {
	Kind, Marker, ExpectedRule, ExpectedEffect string
}

func (c Challenge) valid() bool {
	return (c.Kind == "near" || c.Kind == "far" || c.Kind == "contrast") && len(c.Marker) >= 16 && complete(c.ExpectedRule, c.ExpectedEffect)
}
func (c Challenge) leaks(v any) bool {
	b, e := json.Marshal(v)
	if e != nil {
		return true
	}
	var x any
	if json.Unmarshal(b, &x) != nil {
		return true
	}
	var find func(any) bool
	find = func(v any) bool {
		switch y := v.(type) {
		case string:
			return strings.Contains(y, c.Marker)
		case []any:
			for _, item := range y {
				if find(item) {
					return true
				}
			}
		case map[string]any:
			for k, item := range y {
				if find(k) || find(item) {
					return true
				}
			}
		}
		return false
	}
	return find(x)
}
func (f Flow) generalization(tx *sql.Tx, runs []string) (any, error) {
	results := map[string]string{}
	seen := map[string]bool{}
	briefs := map[string]bool{}
	for _, run := range runs {
		var child Flow
		if get(tx, workflowKey(Input{Scope: f.Scope, Run: run}), &child) != nil || child.Digest != f.Digest || child.Assisted || child.Phase != "completed" || child.Grade != "pass" || child.Probe == "" || briefs[child.Brief] || seen[child.Session] || results[child.Probe] != "" {
			return nil, invalid
		}
		seen[child.Session] = true
		briefs[child.Brief] = true
		results[child.Probe] = child.Artifact
	}
	if len(results) != 3 {
		return nil, invalid
	}
	return results, nil
}

// A deterministic toy interpreter, not an estimate of a model's ability.
// It must discriminate missing identifiers from legitimate falsy values.
func transferCases(l Lesson) map[string]bool {
	explicit := false
	for _, line := range strings.Split(l.Method, "\n") {
		if strings.TrimSpace(line) == "Reject only null" {
			explicit = true
		}
	}
	accepts := func(id any, zeroReserved bool) bool {
		if id == nil {
			return false
		}
		if zeroReserved && id == 0 {
			return false
		}
		return explicit || id != 0 && id != ""
	}
	return map[string]bool{
		"near":     accepts(0, false) && !accepts(nil, false),
		"far":      accepts("", false) && !accepts(nil, false),
		"contrast": !accepts(0, true) && accepts(1, true),
	}
}
func contrast(old, new Lesson) (map[string]map[string]bool, error) {
	stripped := new
	stripped.Method = strings.ReplaceAll(new.Method, "Reject only null", "")
	r := map[string]map[string]bool{"before": transferCases(old), "revised": transferCases(new), "ablated": transferCases(stripped)}
	for _, kind := range []string{"near", "far", "contrast"} {
		if !r["revised"][kind] || kind != "contrast" && (r["before"][kind] || r["ablated"][kind]) {
			return nil, invalid
		}
	}
	return r, nil
}
