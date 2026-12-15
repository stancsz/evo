package learning

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const fixtureCheckID = "fixture"
const crlfRuleID = "normalize_crlf_before_match"

var builtinsOnce sync.Once
var builtinsErr error

// RegisterBuiltins adds the package's deterministic fixture check. It is safe to call repeatedly.
func RegisterBuiltins() error {
	builtinsOnce.Do(func() { builtinsErr = RegisterCheck(fixtureCheckID, checkFixtures) })
	return builtinsErr
}

func checkFixtures(_ context.Context, request CheckRequest) (CheckResult, error) {
	if request.CheckID != fixtureCheckID || !fixtureCRLFBehavior() || (request.Candidate != nil && len(request.Lessons) != 0) {
		return CheckResult{Passed: false}, nil
	}
	if request.Candidate != nil {
		evidenceID, ruleID, err := validatedLessonRule(request.Candidate.Markdown, request.Scope.SkillID)
		if err != nil || ruleID != crlfRuleID {
			return CheckResult{Passed: false}, nil
		}
		return CheckResult{Passed: true, EvidenceIDs: []string{evidenceID}}, nil
	}
	if len(request.Lessons) == 0 {
		return CheckResult{Passed: fixtureCRLFBehavior()}, nil
	}
	evidenceIDs := make([]string, 0, len(request.Lessons))
	for _, lesson := range request.Lessons {
		evidenceID, ruleID, err := validatedLessonRule(lesson.Markdown, request.Scope.SkillID)
		if err != nil || ruleID != crlfRuleID || evidenceID != lesson.EvidenceID {
			return CheckResult{Passed: false}, nil
		}
		evidenceIDs = append(evidenceIDs, evidenceID)
	}
	return CheckResult{Passed: true, EvidenceIDs: evidenceIDs}, nil
}

func fixtureCRLFBehavior() bool {
	input := "ERROR:\r\nconnection reset\r\nretryable"
	want := "ERROR:\nconnection reset\nretryable"
	got := normalizeCRLF(input)
	return got == want && strings.Contains(got, "ERROR:\nconnection reset") && !strings.Contains(got, "ERROR:\npermission denied")
}

func normalizeCRLF(input string) string { return strings.ReplaceAll(input, "\r\n", "\n") }

func validatedLessonRule(markdown, skillID string) (string, string, error) {
	evidenceID, err := EvidenceID(markdown)
	if err != nil {
		return "", "", err
	}
	fields, err := parseFrontMatter(markdown)
	if err != nil {
		return "", "", err
	}
	if !hasScopeTag(markdown, skillID) {
		return "", "", errors.New("lesson skill tag mismatch")
	}
	return evidenceID, fields["rule"], nil
}

type materializedFixture struct {
	Name           string `json:"name"`
	Input          string `json:"input"`
	ExpectedOutput string `json:"expected_output"`
	Contains       string `json:"contains"`
	ExpectedMatch  bool   `json:"expected_match"`
}

type skillRunReport struct {
	State      string   `json:"state"`
	SkillState string   `json:"skill_state"`
	Rule       string   `json:"rule"`
	Passed     bool     `json:"passed"`
	Fixtures   []string `json:"fixtures"`
}

func runSkillDir(skillDir string) (skillRunReport, error) {
	info, err := os.Lstat(skillDir)
	if err != nil {
		return skillRunReport{}, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return skillRunReport{}, errors.New("skill directory must be a real directory")
	}
	skillBytes, err := readRegularFile(filepath.Join(skillDir, "SKILL.md"), maxLessonBytes)
	if err != nil {
		return skillRunReport{}, err
	}
	fields, err := parseFrontMatter(string(skillBytes))
	if err != nil {
		return skillRunReport{}, err
	}
	scope := Scope{SkillID: fields["skill_id"], Version: fields["version"], Trigger: fields["trigger"]}
	if err := validScope(scope); err != nil {
		return skillRunReport{}, err
	}
	if fields["status"] != "inactive" || transforms[fields["rule"]].apply == nil {
		return skillRunReport{}, errors.New("skill must be an inactive allowlisted candidate")
	}
	fixtureBytes, err := readRegularFile(filepath.Join(skillDir, "fixtures.json"), maxLessonBytes)
	if err != nil {
		return skillRunReport{}, err
	}
	var fixtures []materializedFixture
	decoderErr := json.Unmarshal(fixtureBytes, &fixtures)
	if decoderErr != nil || len(fixtures) != 2 {
		return skillRunReport{}, errors.New("candidate must include exactly two regression fixtures")
	}
	names, err := evaluate(fields["rule"], fixtures)
	if err != nil {
		return skillRunReport{}, err
	}
	report := skillRunReport{State: "empty", SkillState: "inactive", Rule: fields["rule"], Passed: true, Fixtures: names}
	return report, nil
}

func runSkillDirCommand(args []string) error {
	fs := flag.NewFlagSet("run --skill-dir", flag.ContinueOnError)
	stdin := fs.Bool("stdin", false, "apply verified rule to stdin")
	cases := fs.String("cases", "", "independent held-out regression cases")
	skillDir := fs.String("skill-dir", "", "staged declarative skill directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || *skillDir == "" {
		return errors.New("run --skill-dir requires one skill directory and no extra arguments")
	}
	report, err := runSkillDir(*skillDir)
	if err != nil {
		return err
	}
	if *cases != "" {
		tests, _, err := readCases(*cases)
		if err != nil {
			return err
		}
		report.Fixtures, err = evaluate(report.Rule, tests)
		if err != nil {
			return err
		}
	}
	if *stdin {
		data, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<20+1))
		if err != nil {
			return err
		}
		if len(data) > 1<<20 {
			return errors.New("input exceeds 1 MiB")
		}
		_, err = fmt.Print(transforms[report.Rule].apply(string(data)))
		return err
	}
	encoded, _ := json.Marshal(report)
	fmt.Println(string(encoded))
	return nil
}

type materializationProvenance struct {
	SchemaVersion      int      `json:"schema_version"`
	State              string   `json:"state"`
	SkillID            string   `json:"skill_id"`
	SourceVersion      string   `json:"source_version"`
	NextVersion        string   `json:"next_version"`
	Trigger            string   `json:"trigger"`
	CheckID            string   `json:"check_id"`
	LessonRowID        string   `json:"lesson_row_id"`
	EvidenceID         string   `json:"evidence_id"`
	LessonSHA256       string   `json:"lesson_sha256"`
	SourceSkillSHA256  string   `json:"source_skill_sha256"`
	SuccessfulRunIDs   []string `json:"successful_run_ids"`
	SuccessfulRunCount int      `json:"successful_run_count"`
	Rule               string   `json:"rule"`
}

func materializeCommand(args []string) error {
	fs := flag.NewFlagSet("materialize", flag.ContinueOnError)
	skillID := fs.String("skill", "", "source skill ID")
	version := fs.String("version", "", "active source version")
	trigger := fs.String("trigger", "", "exact skill trigger")
	checkID := fs.String("check", "", "trusted check ID")
	cases := fs.String("cases", "", "verified author suite")
	lessonEvidenceID := fs.String("lesson", "", "verified lesson evidence ID")
	sourceDir := fs.String("source", "", "active source skill directory")
	outDir := fs.String("out", "", "new inactive skill output directory")
	nextVersion := fs.String("next-version", "", "new skill version")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || *skillID == "" || *version == "" || *trigger == "" || *checkID == "" || *lessonEvidenceID == "" || *sourceDir == "" || *outDir == "" || *nextVersion == "" {
		return errors.New("materialize requires --skill, --version, --trigger, --check, --lesson, --source, --out, and --next-version")
	}
	scope := Scope{SkillID: *skillID, Version: *version, Trigger: *trigger}
	if err := validScope(scope); err != nil {
		return err
	}
	if err := validScope(Scope{SkillID: *skillID, Version: *nextVersion, Trigger: *trigger}); err != nil || *nextVersion == *version {
		return errors.New("next version must be a valid new identifier")
	}
	if *checkID == "cases" {
		_, key, err := readCases(*cases)
		if err != nil {
			return err
		}
		*checkID = key
	} else if *checkID != fixtureCheckID || *cases != "" {
		return errors.New("materialization requires the trusted fixture check")
	}
	workingDir, err := os.Getwd()
	if err != nil {
		return err
	}
	outPath, err := filepath.Abs(*outDir)
	if err != nil {
		return err
	}
	relativeOut, err := filepath.Rel(workingDir, outPath)
	if err != nil || relativeOut == "." || relativeOut == ".." || filepath.IsAbs(relativeOut) || strings.HasPrefix(relativeOut, ".."+string(os.PathSeparator)) {
		return errors.New("output must be a new subdirectory of the current working directory")
	}
	if _, err := os.Lstat(outPath); err == nil {
		return errors.New("output already exists; refusing to overwrite")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	parent := filepath.Dir(outPath)
	parentInfo, err := os.Lstat(parent)
	if err != nil {
		return fmt.Errorf("output parent must already exist: %w", err)
	}
	if !parentInfo.IsDir() || parentInfo.Mode()&os.ModeSymlink != 0 {
		return errors.New("output parent must be a real directory")
	}
	sourceBytes, err := readSkillSource(*sourceDir)
	if err != nil {
		return err
	}
	sourceFields, err := parseFrontMatter(string(sourceBytes))
	if err != nil {
		return fmt.Errorf("source skill metadata: %w", err)
	}
	if sourceFields["status"] != "active" || sourceFields["skill_id"] != scope.SkillID || sourceFields["version"] != scope.Version || sourceFields["trigger"] != scope.Trigger {
		return errors.New("source must be active and match the explicit skill, version, and trigger")
	}
	store, err := openDefault()
	if err != nil {
		return err
	}
	defer store.Close()
	if on, e := store.LearningEnabled(context.Background()); e != nil || !on {
		return ErrDisabled
	}
	lesson, runIDs, err := store.materializationSource(context.Background(), scope, *checkID, *lessonEvidenceID)
	if err != nil {
		return err
	}
	evidenceID, ruleID, err := validatedLessonRule(lesson.Markdown, scope.SkillID)
	if err != nil || evidenceID != lesson.EvidenceID || transforms[ruleID].apply == nil {
		return errors.New("current lesson does not contain the allowlisted validated rule")
	}
	provenance := materializationProvenance{
		SchemaVersion: 1, State: "inactive", SkillID: scope.SkillID, SourceVersion: scope.Version,
		NextVersion: *nextVersion, Trigger: scope.Trigger, CheckID: *checkID, LessonRowID: lesson.ID,
		EvidenceID: lesson.EvidenceID, LessonSHA256: hash(lesson.Markdown), SourceSkillSHA256: hash(string(sourceBytes)),
		SuccessfulRunIDs: runIDs, SuccessfulRunCount: len(runIDs), Rule: ruleID,
	}
	files, err := materializedFiles(scope, *nextVersion, provenance)
	if err == nil {
		// Keep explicitly marked non-negotiable constraints in the staged draft.
		body := strings.ReplaceAll(string(sourceBytes), "\r\n", "\n")
		if a := strings.Index(body, "\n## Always-on rules\n"); a >= 0 {
			rules := body[a+1:]
			if b := strings.Index(rules, "\n## "); b >= 0 {
				rules = rules[:b]
			}
			files["SKILL.md"] = append(files["SKILL.md"], []byte("\n"+rules+"\n")...)
		}
	}
	if err != nil {
		return err
	}
	stage, err := os.MkdirTemp(parent, ".materialize-stage-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(stage, name), content, 0600); err != nil {
			return err
		}
	}
	if _, err := runSkillDir(stage); err != nil {
		return fmt.Errorf("staged candidate failed empty-state regression run: %w", err)
	}
	if err := os.Mkdir(outPath, 0700); err != nil {
		if errors.Is(err, os.ErrExist) {
			return errors.New("output appeared during materialization; refusing to overwrite")
		}
		return err
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := os.Rename(filepath.Join(stage, name), filepath.Join(outPath, name)); err != nil {
			return fmt.Errorf("output created but file %s could not be staged: %w", name, err)
		}
	}
	fmt.Printf("materialized inactive %s version %s from %d successful runs; staged regression checks passed\n", scope.SkillID, *nextVersion, len(runIDs))
	return nil
}

func materializedFiles(scope Scope, nextVersion string, provenance materializationProvenance) (map[string][]byte, error) {
	op := transforms[provenance.Rule]
	skill := "---\nname: " + strconv.Quote(scope.SkillID) + "\ndescription: " + strconv.Quote(op.description) + "\n" +
		"skill_id: " + strconv.Quote(scope.SkillID) + "\n" +
		"version: " + strconv.Quote(nextVersion) + "\n" +
		"trigger: " + strconv.Quote(scope.Trigger) + "\n" +
		"status: inactive\nrule: " + provenance.Rule + "\n---\n" +
		"# Recovery rule\n\n" +
		op.description + "\n" +
		"This candidate remains inactive until separately reviewed and activated.\n"
	fixtures := op.tests
	provenanceBytes, err := json.MarshalIndent(provenance, "", "  ")
	if err != nil {
		return nil, err
	}
	fixtureBytes, err := json.MarshalIndent(fixtures, "", "  ")
	if err != nil {
		return nil, err
	}
	return map[string][]byte{"SKILL.md": []byte(skill), "provenance.json": provenanceBytes, "fixtures.json": fixtureBytes}, nil
}

func (s *SQLiteStore) materializationSource(ctx context.Context, scope Scope, checkID, evidenceID string) (Lesson, []string, error) {
	if err := validScope(scope); err != nil {
		return Lesson{}, nil, err
	}
	if (checkID != fixtureCheckID && !strings.HasPrefix(checkID, "cases.")) || evidenceID == "" {
		return Lesson{}, nil, errors.New("a lesson and the fixture check are required")
	}
	var lesson Lesson
	var created string
	err := s.db.QueryRowContext(ctx, `SELECT id,evidence_id,markdown,created_at,use_count FROM lessons WHERE skill_id=? AND version=? AND trigger_code=? AND evidence_id=? AND status='verified'`, scope.SkillID, scope.Version, scope.Trigger, evidenceID).Scan(&lesson.ID, &lesson.EvidenceID, &lesson.Markdown, &created, &lesson.UseCount)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Lesson{}, nil, errors.New("active verified lesson not found in the exact scope")
		}
		return Lesson{}, nil, err
	}
	lesson.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	if time.Since(lesson.CreatedAt) > s.retention {
		return Lesson{}, nil, errors.New("expired lesson")
	}
	contentHash := hash(lesson.Markdown)
	rows, err := s.db.QueryContext(ctx, `SELECT u.run_id FROM lesson_usage u JOIN runs r ON r.id=u.run_id
WHERE u.scope_hash=? AND u.skill_id=? AND u.version=? AND u.trigger_code=? AND u.check_id=? AND u.lesson_id=? AND u.content_hash=?
AND r.scope_hash=u.scope_hash AND r.outcome='verified' ORDER BY u.created_at,u.run_id`, scopeHash(scope), scope.SkillID, scope.Version, scope.Trigger, checkID, lesson.ID, contentHash)
	if err != nil {
		return Lesson{}, nil, err
	}
	defer rows.Close()
	runIDs := []string{}
	seen := map[string]bool{}
	for rows.Next() {
		var runID string
		if err := rows.Scan(&runID); err != nil {
			return Lesson{}, nil, err
		}
		if !seen[runID] {
			seen[runID] = true
			runIDs = append(runIDs, runID)
		}
	}
	if err := rows.Err(); err != nil {
		return Lesson{}, nil, err
	}
	if len(runIDs) < 2 {
		return Lesson{}, nil, fmt.Errorf("materialization requires two distinct successful uses of this active lesson, scope, check, and content hash; found %d", len(runIDs))
	}
	return lesson, runIDs, nil
}

func readSkillSource(dir string) ([]byte, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("source must be a real skill directory")
	}
	return readRegularFile(filepath.Join(dir, "SKILL.md"), maxLessonBytes)
}

func readRegularFile(path string, maxBytes int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() > maxBytes {
		return nil, errors.New("expected a bounded regular file")
	}
	return os.ReadFile(path)
}

func parseFrontMatter(markdown string) (map[string]string, error) {
	markdown = strings.ReplaceAll(markdown, "\r\n", "\n")
	if !strings.HasPrefix(markdown, "---\n") {
		return nil, errors.New("metadata must start with simple front matter")
	}
	end := strings.Index(markdown[4:], "\n---\n")
	if end < 0 {
		return nil, errors.New("metadata front matter is not closed")
	}
	fields := map[string]string{}
	inTagsList := false
	for _, line := range strings.Split(markdown[4:4+end], "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "- ") && inTagsList {
			continue
		}
		key, rawValue, ok := strings.Cut(line, ":")
		key = strings.TrimSpace(key)
		if !ok || key == "" {
			return nil, errors.New("metadata contains a non-declarative field")
		}
		if _, exists := fields[key]; exists {
			return nil, errors.New("metadata contains a duplicate field")
		}
		value := strings.TrimSpace(rawValue)
		if strings.HasPrefix(value, "\"") {
			decoded, err := strconv.Unquote(value)
			if err != nil {
				return nil, errors.New("metadata has an invalid quoted value")
			}
			value = decoded
		} else if strings.HasPrefix(value, "'") {
			if len(value) < 2 || !strings.HasSuffix(value, "'") {
				return nil, errors.New("metadata has an invalid quoted value")
			}
			value = value[1 : len(value)-1]
		}
		fields[key] = value
		inTagsList = key == "tags" && value == ""
	}
	return fields, nil
}
