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
