package learning

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// A lesson can select a named pure transformation. No text from a wiki is evaluated.
type transform struct {
	description string
	apply       func(string) string
	tests       []materializedFixture
}

var transforms = map[string]transform{
	crlfRuleID: {"Normalize CRLF to LF before matching.", normalizeCRLF, []materializedFixture{
		{"multiline", "first\r\nsecond", "first\nsecond", "first\nsecond", true},
		{"negative", "same", "same", "absent", false},
	}},
	"trim_space": {"Remove leading and trailing whitespace.", strings.TrimSpace, []materializedFixture{
		{"padded", "  item  ", "item", "item", true}, {"keep-interior", "a b", "a b", "ab", false},
	}},
	"collapse_whitespace": {"Replace whitespace runs with a single space.", func(s string) string { return strings.Join(strings.Fields(s), " ") }, []materializedFixture{
		{"columns", "a\t  b", "a b", "a b", true}, {"negative", "a b", "a b", "ab", false},
	}},
	"case_fold_lower": {"Convert text to Unicode lowercase.", strings.ToLower, []materializedFixture{
		{"caps", "Done", "done", "done", true}, {"negative", "new", "new", "old", false},
	}},
}

func readCases(path string) ([]materializedFixture, string, error) {
	data, err := readRegularFile(path, maxLessonBytes)
	if err != nil {
		return nil, "", err
	}
	var cases []materializedFixture
	if err := json.Unmarshal(data, &cases); err != nil || len(cases) < 2 || len(cases) > 100 {
		return nil, "", errors.New("supply 2 to 100 JSON regression cases")
	}
	return cases, "cases." + hash(string(data))[:40], nil
}

func evaluate(rule string, tests []materializedFixture) ([]string, error) {
	op, ok := transforms[rule]
	if !ok {
		return nil, errors.New("unknown declarative rule")
	}
	seen := map[string]bool{}
	names := []string{}
	pos, neg, changed := false, false, false
	for _, test := range tests {
		if test.Name == "" || seen[test.Name] || test.Contains == "" {
			return nil, errors.New("cases require unique names and nonempty match text")
		}
		seen[test.Name] = true
		actual := op.apply(test.Input)
		hit := strings.Contains(actual, test.Contains)
		if actual != test.ExpectedOutput || hit != test.ExpectedMatch {
			return nil, fmt.Errorf("case %d failed", len(names)+1)
		}
		pos = pos || hit
		neg = neg || !hit
		changed = changed || actual != test.Input
		names = append(names, test.Name)
	}
	if !pos || !neg || !changed {
		return nil, errors.New("need a positive, a negative and a changed result")
	}
	return names, nil
}

func caseVerifier(tests []materializedFixture) CheckFunc {
	return func(_ context.Context, r CheckRequest) (CheckResult, error) {
		result := CheckResult{Passed: true}
		lessons := r.Lessons
		if r.Candidate != nil {
			lessons = []Lesson{{Markdown: r.Candidate.Markdown}}
		}
		for _, l := range lessons {
			id, rule, err := validatedLessonRule(l.Markdown, r.Scope.SkillID)
			if err != nil || l.EvidenceID != "" && l.EvidenceID != id {
				return CheckResult{}, nil
			}
			if _, err = evaluate(rule, tests); err != nil {
				return CheckResult{}, nil
			}
			result.EvidenceIDs = append(result.EvidenceIDs, id)
		}
		return result, nil
	}
}
