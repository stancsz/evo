package transfer

import (
	"database/sql"
	"errors"
	"strings"
)

// The roster contains signed releases only. The most recent usable one wins.
func rosterKey(s Scope) string { s.Version = ""; return hash(s.Project) + "/releases/" + hash(s) }
func register(tx *sql.Tx, s Scope) error {
	var versions []string
	k := rosterKey(s)
	if e := get(tx, k, &versions); e != nil && e != sql.ErrNoRows {
		return e
	}
	return put(tx, k, append(versions, s.Version), true)
}
func active(tx *sql.Tx, scope Scope) (any, error) {
	var versions []string
	if err := get(tx, rosterKey(scope), &versions); err != nil {
		return nil, err
	}
	for n := len(versions) - 1; n >= 0; n-- {
		scope.Version = versions[n]
		k := hash(scope.Project) + "/state/" + hash(scope)
		var s State
		if err := get(tx, k, &s); err != nil {
			return nil, err
		}
		if s.Status == "qualified" && approved(tx, k, s) {
			return map[string]any{"version": scope.Version, "digest": s.Digest, "instruction": markdown(scope.Skill, s.Lesson, 1), "review_due": s.Uses < 5 || (s.Uses+1)%10 == 0}, nil
		}
	}
	return nil, errors.New("no approved revision")
}
func approved(tx *sql.Tx, k string, s State) bool {
	if s.Approval == "" {
		return false
	}
	var r Request
	if get(tx, k+"/review/"+s.Approval, &r) != nil || r.Digest != s.Digest || k != hash(r.Project)+"/state/"+hash(r.Scope) {
		return false
	}
	var id string
	var teacher Contribution
	if get(tx, k+"/source", &id) != nil || get(tx, hash(r.Project)+"/source/"+hash(id), &teacher) != nil || hash([]any{r.Scope, teacher, s.Lesson}) != s.Digest {
		return false
	}
	p := evaluate(r)
	return p.Pass && p.Binding == s.Approval && signed(p.Binding, r.Signature)
}
func simulated(v string) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	return v == "mock" || strings.HasPrefix(v, "mock-") || strings.HasPrefix(v, "simulated:")
}
