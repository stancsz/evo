package transfer

// A finite decision table, never executable lesson text. Exceptions precede rules.
type Principle struct {
	ID, Invariant, Variable string
	When, Except            map[string]string
	Result, Otherwise       string
}

func matches(conditions, facts map[string]string) bool {
	if len(conditions) == 0 {
		return false
	}
	for k, v := range conditions {
		if got, ok := facts[k]; !ok || got != v {
			return false
		}
	}
	return true
}
func decide(p Principle, facts map[string]string, enabled bool) string {
	if enabled && matches(p.When, facts) && !matches(p.Except, facts) {
		return p.Result
	}
	return p.Otherwise
}
func (p Principle) valid() bool {
	return complete(p.ID, p.Invariant, p.Variable, p.Result, p.Otherwise) && len(p.When) > 0 && p.Result != p.Otherwise
}

type probeCase struct {
	Kind  string
	Facts map[string]string
	Want  string
}
type domain struct {
	Rule  Principle
	Cases []probeCase
}

func domains() []domain {
	var out []domain
	conditions := [][2]string{{"pending", "matched"}, {"edit", "unsaved"}, {"goal", "primary"}, {"operation", "protected"}, {"field", "separator"}}
	for index, v := range [][8]string{
		{"identity", "valid identifiers survive", "id", "zero", "empty", "reserved", "accept", "ignore"},
		{"file", "preserve unsaved work", "operation", "save", "upload", "discard-confirmed", "retain", "clear"},
		{"layout", "one dominant action", "surface", "toolbar", "mobile", "peer-actions", "emphasize", "equal"},
		{"permission", "require approval", "resource", "file", "account", "preauthorized", "ask", "allow"},
		{"format", "escape separators", "format", "csv", "tsv", "already-escaped", "escape", "copy"},
	} {
		cond := conditions[index]
		p := Principle{v[0], v[1], v[2], map[string]string{cond[0]: cond[1]}, map[string]string{"exception": v[5]}, v[6], v[7]}
		makeCase := func(kind, value, exception, want string) probeCase {
			return probeCase{kind, map[string]string{v[2]: value, cond[0]: cond[1], "exception": exception}, want}
		}
		out = append(out, domain{p, []probeCase{makeCase("near", v[3], "", v[6]), makeCase("far", v[4], "", v[6]), makeCase("contrast", v[3], v[5], v[7])}})
	}
	return out
}
func transferCases(p Principle, cases []probeCase, enabled bool) map[string]bool {
	out := map[string]bool{}
	for _, c := range cases {
		out[c.Kind] = decide(p, c.Facts, enabled) == c.Want
	}
	return out
}
func contrast(old, new Lesson) (map[string]map[string]bool, error) {
	d := domains()[0]
	if new.Principle == nil || !new.Principle.valid() {
		return nil, invalid
	}
	d.Rule = *new.Principle
	has := func(l Lesson) bool { return l.Principle != nil && l.Principle.ID == d.Rule.ID }
	r := map[string]map[string]bool{"before": transferCases(d.Rule, d.Cases, has(old)), "revised": transferCases(d.Rule, d.Cases, has(new)), "ablated": transferCases(d.Rule, d.Cases, false)}
	for _, kind := range []string{"near", "far", "contrast"} {
		if !r["revised"][kind] || kind != "contrast" && (r["before"][kind] || r["ablated"][kind]) {
			return nil, invalid
		}
	}
	return r, nil
}
