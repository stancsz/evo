package learning

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"
)

var (
	ErrVerificationFailed = errors.New("trusted verification failed")
	ErrCheckUnavailable   = errors.New("trusted check is not registered")
	ErrDisabled           = errors.New("learning is disabled")
	scopePattern          = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)
	evidencePattern       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
)

const maxLessonBytes = 64 * 1024

type Scope struct{ SkillID, Version, Trigger string }
type Lesson struct {
	ID, EvidenceID, Markdown string
	CreatedAt                time.Time
	UseCount                 int
}
type Candidate struct{ Markdown string }
type CheckRequest struct {
	Scope     Scope
	CheckID   string
	Lessons   []Lesson
	Candidate *Candidate
}
type CheckResult struct {
	Passed      bool
	EvidenceIDs []string
}
type CheckFunc func(context.Context, CheckRequest) (CheckResult, error)
type RunRequest struct {
	Scope     Scope
	CheckID   string
	Candidate *Candidate
}
type RunResult struct {
	RunID             string
	TelemetryWarning  string `json:",omitempty"`
	Outcome           string
	LessonsUsed       int
	Checks            int
	Quarantined       int
	CandidatePromoted bool
	CandidateRejected bool
	Elapsed           time.Duration
}

type RetrievalStats struct{ Hits, Experiences int }
type Metric struct {
	Retrieval                     *RetrievalStats
	RunID, Operation              string
	ResponseBytes                 int64
	Outcome                       string
	LessonsUsed, Checks, Promoted int
	Elapsed                       time.Duration
	ScopeHash                     string
	CreatedAt                     time.Time
}

type RunStore interface {
	LearningEnabled(context.Context) (bool, error)
	TelemetryEnabled(context.Context) (bool, error)
	Lessons(context.Context, Scope) ([]Lesson, error)
	CommitRun(context.Context, Scope, RunResult, []string, *Lesson, int, time.Time) error
	AppendTelemetry(context.Context, Metric) error
}

func validScope(scope Scope) error {
	for name, value := range map[string]string{"skill": scope.SkillID, "version": scope.Version, "trigger": scope.Trigger} {
		if !scopePattern.MatchString(value) {
			return fmt.Errorf("invalid %s identifier", name)
		}
	}
	return nil
}

// EvidenceID parses the minimal OKF front matter and returns its stable sb_id.
// Markdown is inert: parsing never loads or evaluates embedded code.
func EvidenceID(markdown string) (string, error) {
	if len(markdown) == 0 || len(markdown) > maxLessonBytes {
		return "", errors.New("lesson size is invalid")
	}
	markdown = strings.ReplaceAll(markdown, "\r\n", "\n")
	if !strings.HasPrefix(markdown, "---\n") {
		return "", errors.New("lesson must start with OKF front matter")
	}
	end := strings.Index(markdown[4:], "\n---\n")
	if end < 0 {
		return "", errors.New("lesson front matter is not closed")
	}
	front := strings.Split(markdown[4:4+end], "\n")
	fields := map[string]string{}
	for _, line := range front {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		value = strings.Trim(value, "\"'")
		if key == "type" || key == "sb_id" {
			fields[key] = value
		}
	}
	if fields["type"] != "Recovery" {
		return "", errors.New("lesson type must be Recovery")
	}
	if !evidencePattern.MatchString(fields["sb_id"]) {
		return "", errors.New("lesson sb_id is not a valid evidence ID")
	}
	return fields["sb_id"], nil
}

func Run(ctx context.Context, store RunStore, request RunRequest, check CheckFunc) (RunResult, error) {
	started := time.Now()
	result := RunResult{Outcome: "check_error"}
	if store == nil || check == nil {
		return result, errors.New("store and trusted check are required")
	}
	if err := validScope(request.Scope); err != nil {
		return result, err
	}
	if !checkIDPattern.MatchString(request.CheckID) {
		return result, errors.New("invalid check identifier")
	}
	enabled, err := store.LearningEnabled(ctx)
	if err != nil {
		return result, err
	}
	if !enabled {
		result.Outcome = "disabled"
		return result, ErrDisabled
	}
	lessons, err := store.Lessons(ctx, request.Scope)
	if err != nil {
		return result, err
	}
	result.LessonsUsed = len(lessons)
	checkResult, checkErr := check(ctx, CheckRequest{Scope: request.Scope, CheckID: request.CheckID, Lessons: lessons})
	result.Checks = 1
	verifiedUses := []Lesson(nil)
	quarantine := []string{}
	if checkErr != nil || !checkResult.Passed {
		result.Outcome = "verification_failed"
		for _, lesson := range lessons {
			quarantine = append(quarantine, lesson.ID)
		}
		result.Quarantined = len(quarantine)
	} else {
		result.Outcome = "verified"
		if evidenceIDsMatchLessons(checkResult.EvidenceIDs, lessons) {
			verifiedUses = lessons
		}
	}
	var promoted *Lesson
	if result.Outcome == "verified" && request.Candidate != nil {
		candidateID, candidateErr := EvidenceID(request.Candidate.Markdown)
		if candidateErr == nil && hasScopeTag(request.Candidate.Markdown, request.Scope.SkillID) {
			candidateResult, candidateCheckErr := check(ctx, CheckRequest{Scope: request.Scope, CheckID: request.CheckID, Candidate: request.Candidate})
			result.Checks++
			if candidateCheckErr == nil && candidateResult.Passed && len(candidateResult.EvidenceIDs) == 1 && candidateResult.EvidenceIDs[0] == candidateID {
				promoted = &Lesson{ID: newID(), EvidenceID: candidateID, Markdown: strings.ReplaceAll(request.Candidate.Markdown, "\r\n", "\n"), CreatedAt: time.Now().UTC()}
				result.CandidatePromoted = true
			} else {
				result.CandidateRejected = true
			}
		} else {
			result.CandidateRejected = true
		}
	}
	result.Elapsed = time.Since(started)
	committedAt := time.Now().UTC()
	result.RunID = newID()
	var commitErr error
	if detailed, ok := store.(interface {
		commitRunWithUsage(context.Context, Scope, RunResult, []string, *Lesson, int, time.Time, string, string, []Lesson) error
	}); ok {
		commitErr = detailed.commitRunWithUsage(ctx, request.Scope, result, quarantine, promoted, result.Checks, committedAt, request.CheckID, result.RunID, verifiedUses)
	} else {
		commitErr = store.CommitRun(ctx, request.Scope, result, quarantine, promoted, result.Checks, committedAt)
	}
	if commitErr != nil {
		return result, commitErr
	}
	telemetryEnabled, err := store.TelemetryEnabled(ctx)
	if err != nil {
		result.TelemetryWarning = "settings unavailable"
	}
	if telemetryEnabled && os.Getenv("OTEL_SDK_DISABLED") != "true" {
		metric := Metric{RunID: result.RunID, Operation: "learning.run", Outcome: result.Outcome, LessonsUsed: result.LessonsUsed, Checks: result.Checks, ScopeHash: scopeHash(request.Scope), CreatedAt: time.Now().UTC(), Elapsed: result.Elapsed}
		if result.CandidatePromoted {
			metric.Promoted = 1
		}
		if err := store.AppendTelemetry(ctx, metric); err != nil {
			result.TelemetryWarning = "local export failed"
		}
	}
	if result.Outcome != "verified" {
		return result, ErrVerificationFailed
	}
	return result, nil
}

func evidenceIDsMatchLessons(ids []string, lessons []Lesson) bool {
	if len(ids) != len(lessons) {
		return false
	}
	remaining := make(map[string]int, len(ids))
	for _, id := range ids {
		remaining[id]++
	}
	for _, lesson := range lessons {
		if remaining[lesson.EvidenceID] == 0 {
			return false
		}
		remaining[lesson.EvidenceID]--
	}
	return true
}

func hasScopeTag(markdown, expected string) bool {
	markdown = strings.ReplaceAll(markdown, "\r\n", "\n")
	if !strings.HasPrefix(markdown, "---\n") {
		return false
	}
	end := strings.Index(markdown[4:], "\n---\n")
	if end < 0 {
		return false
	}
	inTags := false
	for _, line := range strings.Split(markdown[4:4+end], "\n") {
		trimmed := strings.TrimSpace(line)
		if key, value, ok := strings.Cut(trimmed, ":"); ok {
			if strings.TrimSpace(key) == "tags" {
				inTags = true
				value = strings.Trim(strings.TrimSpace(value), "[]")
				for _, item := range strings.Split(value, ",") {
					if strings.Trim(strings.TrimSpace(item), "\"'") == expected {
						return true
					}
				}
				continue
			}
			inTags = false
		}
		if inTags && strings.HasPrefix(trimmed, "- ") && strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "- ")), "\"'") == expected {
			return true
		}
	}
	return false
}
