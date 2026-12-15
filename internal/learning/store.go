package learning

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type SQLiteStore struct {
	db                     *sql.DB
	root                   string
	maxLessons, maxMetrics int
	retention              time.Duration
	telemetryLines         int
}

func Open(home string) (*SQLiteStore, error) {
	if home == "" {
		return nil, errors.New("state directory is required")
	}
	if strings.ContainsAny(home, "?#") || strings.HasPrefix(home, "file:") {
		return nil, errors.New("invalid state path")
	}
	if err := os.MkdirAll(home, 0700); err != nil {
		return nil, err
	}
	if info, e := os.Lstat(home); e != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("require a private real state directory")
	}
	path := filepath.Join(home, "learning.sqlite")
	if info, e := os.Lstat(path); e == nil && !info.Mode().IsRegular() {
		return nil, errors.New("invalid state file")
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	store := &SQLiteStore{db: db, root: home, maxLessons: 2000, maxMetrics: 20000, retention: 90 * 24 * time.Hour, telemetryLines: 10000}
	if _, err := db.Exec(`PRAGMA busy_timeout=5000;
CREATE TABLE IF NOT EXISTS settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS lessons (
 id TEXT PRIMARY KEY, skill_id TEXT NOT NULL, version TEXT NOT NULL, trigger_code TEXT NOT NULL,
 evidence_id TEXT NOT NULL, markdown TEXT NOT NULL, status TEXT NOT NULL CHECK(status IN ('verified','quarantined')),
 created_at TEXT NOT NULL, last_used_at TEXT, use_count INTEGER NOT NULL DEFAULT 0,
 UNIQUE(skill_id, version, trigger_code, evidence_id));
CREATE INDEX IF NOT EXISTS lessons_scope ON lessons(skill_id,version,trigger_code,status,created_at);
CREATE TABLE IF NOT EXISTS runs (
 id TEXT PRIMARY KEY, scope_hash TEXT NOT NULL, outcome TEXT NOT NULL,
 lessons_used INTEGER NOT NULL, checks INTEGER NOT NULL, promoted INTEGER NOT NULL,
 elapsed_ms INTEGER NOT NULL, created_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS lesson_usage (
 run_id TEXT NOT NULL, scope_hash TEXT NOT NULL, skill_id TEXT NOT NULL, version TEXT NOT NULL,
 trigger_code TEXT NOT NULL, check_id TEXT NOT NULL, lesson_id TEXT NOT NULL,
 content_hash TEXT NOT NULL, created_at TEXT NOT NULL,
 PRIMARY KEY(run_id, lesson_id, content_hash));
CREATE INDEX IF NOT EXISTS lesson_usage_scope ON lesson_usage(skill_id,version,trigger_code,check_id,lesson_id,content_hash);
`); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(`INSERT OR IGNORE INTO settings(key,value) VALUES ('learning_enabled','true'),('telemetry_enabled','true')`); err != nil {
		db.Close()
		return nil, err
	}
	return store, nil
}

func (s *SQLiteStore) Close() error { return s.db.Close() }
func (s *SQLiteStore) SetEnabled(ctx context.Context, key string, enabled bool) error {
	if key != "learning_enabled" && key != "telemetry_enabled" {
		return errors.New("invalid setting")
	}
	value := "false"
	if enabled {
		value = "true"
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}
func (s *SQLiteStore) setting(ctx context.Context, key string) (bool, error) {
	var value string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, key).Scan(&value)
	if err != nil {
		return false, err
	}
	return value == "true", nil
}
func (s *SQLiteStore) LearningEnabled(ctx context.Context) (bool, error) {
	return s.setting(ctx, "learning_enabled")
}
func (s *SQLiteStore) TelemetryEnabled(ctx context.Context) (bool, error) {
	return s.setting(ctx, "telemetry_enabled")
}

func (s *SQLiteStore) Lessons(ctx context.Context, scope Scope) ([]Lesson, error) {
	return s.scopedLessons(ctx, scope, "")
}

// Recall never counts a lookup as verified reuse. Expansion repeats the
// eligibility checks and selects the named evidence directly.
func Recall(ctx context.Context, scope Scope, evidence string) ([]Lesson, error) {
	if err := validScope(scope); err != nil {
		return nil, err
	}
	s, err := openDefault()
	if err != nil {
		return nil, err
	}
	defer s.Close()
	on, err := s.LearningEnabled(ctx)
	if err != nil || !on {
		return nil, err
	}
	return s.scopedLessons(ctx, scope, evidence)
}

func (s *SQLiteStore) scopedLessons(ctx context.Context, scope Scope, evidence string) ([]Lesson, error) {
	if err := validScope(scope); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,evidence_id,markdown,created_at,use_count FROM lessons
WHERE skill_id=? AND version=? AND trigger_code=? AND status='verified' AND julianday(created_at)>=julianday(?) AND (?='' OR evidence_id=?) ORDER BY created_at DESC, id LIMIT 100`, scope.SkillID, scope.Version, scope.Trigger, time.Now().UTC().Add(-s.retention).Format(time.RFC3339Nano), evidence, evidence)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Lesson{}
	for rows.Next() {
		var item Lesson
		var created string
		if err := rows.Scan(&item.ID, &item.EvidenceID, &item.Markdown, &created, &item.UseCount); err != nil {
			return nil, err
		}
		item.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *SQLiteStore) CommitRun(ctx context.Context, scope Scope, result RunResult, quarantine []string, promoted *Lesson, checks int, at time.Time) error {
	return s.commitRunWithUsage(ctx, scope, result, quarantine, promoted, checks, at, "", newID(), nil)
}

func (s *SQLiteStore) commitRunWithUsage(ctx context.Context, scope Scope, result RunResult, quarantine []string, promoted *Lesson, checks int, at time.Time, checkID, runID string, used []Lesson) error {
	if err := validScope(scope); err != nil {
		return err
	}
	if result.Outcome != "verified" && result.Outcome != "verification_failed" {
		return errors.New("invalid run outcome")
	}
	if runID == "" {
		return errors.New("run ID is required")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range quarantine {
		if _, err = tx.ExecContext(ctx, `UPDATE lessons SET status='quarantined' WHERE id=? AND status='verified'`, id); err != nil {
			return err
		}
	}
	if promoted != nil {
		if promoted.ID == "" || promoted.Markdown == "" {
			return errors.New("invalid promoted lesson")
		}
		parsed, parseErr := EvidenceID(promoted.Markdown)
		if parseErr != nil || parsed != promoted.EvidenceID || !hasScopeTag(promoted.Markdown, scope.SkillID) {
			return errors.New("promoted lesson evidence mismatch")
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO lessons(id,skill_id,version,trigger_code,evidence_id,markdown,status,created_at) VALUES(?,?,?,?,?,?,'verified',?) ON CONFLICT(skill_id,version,trigger_code,evidence_id) DO UPDATE SET id=excluded.id,markdown=excluded.markdown,status='verified',created_at=excluded.created_at,last_used_at=NULL,use_count=0`, promoted.ID, scope.SkillID, scope.Version, scope.Trigger, promoted.EvidenceID, promoted.Markdown, at.Format(time.RFC3339Nano))
		if err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO runs(id,scope_hash,outcome,lessons_used,checks,promoted,elapsed_ms,created_at) VALUES(?,?,?,?,?,?,?,?)`, runID, scopeHash(scope), result.Outcome, result.LessonsUsed, checks, boolInt(result.CandidatePromoted), result.Elapsed.Milliseconds(), at.Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	if result.Outcome == "verified" && checkID != "" {
		if !checkIDPattern.MatchString(checkID) {
			return errors.New("invalid usage check ID")
		}
		for _, lesson := range used {
			var currentMarkdown, currentEvidence string
			var status string
			err = tx.QueryRowContext(ctx, `SELECT markdown,evidence_id,status FROM lessons WHERE id=? AND skill_id=? AND version=? AND trigger_code=?`, lesson.ID, scope.SkillID, scope.Version, scope.Trigger).Scan(&currentMarkdown, &currentEvidence, &status)
			if err != nil {
				return err
			}
			if status != "verified" || currentEvidence != lesson.EvidenceID || hash(currentMarkdown) != hash(strings.ReplaceAll(lesson.Markdown, "\r\n", "\n")) {
				return errors.New("verified lesson changed before usage could be recorded")
			}
			if _, err = tx.ExecContext(ctx, "UPDATE lessons SET use_count=use_count+1,last_used_at=? WHERE id=?", at.Format(time.RFC3339Nano), lesson.ID); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO lesson_usage(run_id,scope_hash,skill_id,version,trigger_code,check_id,lesson_id,content_hash,created_at) VALUES(?,?,?,?,?,?,?,?,?)`, runID, scopeHash(scope), scope.SkillID, scope.Version, scope.Trigger, checkID, lesson.ID, hash(currentMarkdown), at.Format(time.RFC3339Nano)); err != nil {
				return err
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	return s.prune(ctx, at)
}

func (s *SQLiteStore) addVerifiedLesson(ctx context.Context, scope Scope, markdown string, evidenceID string) error {
	if err := validScope(scope); err != nil {
		return err
	}
	id, err := EvidenceID(markdown)
	if err != nil {
		return err
	}
	if id != evidenceID || !hasScopeTag(markdown, scope.SkillID) {
		return errors.New("evidence ID mismatch")
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO lessons(id,skill_id,version,trigger_code,evidence_id,markdown,status,created_at) VALUES(?,?,?,?,?,?,'verified',?) ON CONFLICT(skill_id,version,trigger_code,evidence_id) DO UPDATE SET markdown=excluded.markdown,status='verified',created_at=excluded.created_at`, newID(), scope.SkillID, scope.Version, scope.Trigger, evidenceID, strings.ReplaceAll(markdown, "\r\n", "\n"), time.Now().UTC().Format(time.RFC3339Nano))
	return err
}
func (s *SQLiteStore) ListLessons(ctx context.Context) ([]Lesson, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,evidence_id,markdown,created_at,use_count FROM lessons WHERE status='verified' ORDER BY created_at DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Lesson{}
	for rows.Next() {
		var l Lesson
		var ts string
		if err := rows.Scan(&l.ID, &l.EvidenceID, &l.Markdown, &ts, &l.UseCount); err != nil {
			return nil, err
		}
		l.CreatedAt, _ = time.Parse(time.RFC3339Nano, ts)
		out = append(out, l)
	}
	return out, rows.Err()
}
func (s *SQLiteStore) Metrics(ctx context.Context) ([]Metric, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT scope_hash,outcome,lessons_used,checks,promoted,elapsed_ms,created_at FROM runs ORDER BY created_at DESC LIMIT 1000`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Metric{}
	for rows.Next() {
		var m Metric
		var ms int64
		var ts string
		if err := rows.Scan(&m.ScopeHash, &m.Outcome, &m.LessonsUsed, &m.Checks, &m.Promoted, &ms, &ts); err != nil {
			return nil, err
		}
		m.Elapsed = time.Duration(ms) * time.Millisecond
		m.CreatedAt, _ = time.Parse(time.RFC3339Nano, ts)
		out = append(out, m)
	}
	return out, rows.Err()
}
func (s *SQLiteStore) AppendTelemetry(ctx context.Context, metric Metric) error {
	return appendOTLP(ctx, s.root, metric, s.telemetryLines)
}
func (s *SQLiteStore) prune(ctx context.Context, now time.Time) error {
	cutoff := now.UTC().Add(-s.retention).Format(time.RFC3339Nano)
	if _, err := s.db.ExecContext(ctx, `DELETE FROM lesson_usage WHERE run_id NOT IN (SELECT id FROM runs)`); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM lessons WHERE created_at<?`, cutoff); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM lessons WHERE created_at<? AND status='verified'`, cutoff); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM runs WHERE created_at<?`, cutoff); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM lesson_usage WHERE run_id NOT IN (SELECT id FROM runs)`); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM lessons WHERE id IN (SELECT id FROM lessons WHERE status='verified' ORDER BY created_at DESC LIMIT -1 OFFSET ?)`, s.maxLessons); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM runs WHERE id IN (SELECT id FROM runs ORDER BY created_at DESC LIMIT -1 OFFSET ?)`, s.maxMetrics); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM lesson_usage WHERE run_id NOT IN (SELECT id FROM runs) OR lesson_id NOT IN (SELECT id FROM lessons WHERE status='verified')`)
	return err
}
func scopeHash(scope Scope) string {
	return hash(scope.SkillID + "\x00" + scope.Version + "\x00" + scope.Trigger)
}
func hash(text string) string { sum := sha256.Sum256([]byte(text)); return hex.EncodeToString(sum[:]) }
func newID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("fallback-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}
func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
func inQuery(format string, values []any) (string, []any) {
	placeholders := make([]string, len(values))
	for i := range placeholders {
		placeholders[i] = "?"
	}
	return fmt.Sprintf(format, strings.Join(placeholders, ",")), values
}
