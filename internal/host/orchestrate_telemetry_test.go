package host

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// telemetryFixture is a local transcript and state of one project.
type telemetryFixture struct {
	home    string
	codex   string
	project string
	session string
	rollout string
	env     OrchestratorEnv
}

func newTelemetryFixture(t *testing.T) telemetryFixture {
	t.Helper()
	root := t.TempDir()
	fixture := telemetryFixture{
		home:    filepath.Join(root, "home"),
		codex:   filepath.Join(root, "codex"),
		project: filepath.Join(root, "project"),
	}
	for _, dir := range []string{fixture.home, fixture.codex, fixture.project} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("dir: %v", err)
		}
	}
	stamp := int64(1797450180000)
	fixture.session = fmt.Sprintf("%012x-1111-7222-8333-444444444444", stamp)
	folder := filepath.Join(fixture.codex, "sessions", "2026", "12", "16")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatalf("sessions: %v", err)
	}
	fixture.rollout = filepath.Join(folder, "rollout-2026-12-16T12-00-00-"+fixture.session+".jsonl")
	t.Setenv("LITE_SKILL_HOME", fixture.home)
	t.Setenv("CODEX_HOME", fixture.codex)
	t.Setenv("CODEX_ORCHESTRATOR_TELEMETRY", "")
	fixture.env = OrchestratorEnv{Home: fixture.home, Project: fixture.project}
	return fixture
}

func (f telemetryFixture) writeRollout(t *testing.T, lines ...string) {
	t.Helper()
	body := ""
	for _, line := range lines {
		body += line + "\n"
	}
	if err := os.WriteFile(f.rollout, []byte(body), 0o600); err != nil {
		t.Fatalf("rollout: %v", err)
	}
}

func (f telemetryFixture) appendRollout(t *testing.T, lines ...string) {
	t.Helper()
	handle, err := os.OpenFile(f.rollout, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatalf("rollout: %v", err)
	}
	defer handle.Close()
	for _, line := range lines {
		if _, err := handle.WriteString(line + "\n"); err != nil {
			t.Fatalf("rollout: %v", err)
		}
	}
}

func (f telemetryFixture) metaLine() string {
	return fmt.Sprintf(`{"type":"session_meta","payload":{"session_id":%q,"cwd":%q}}`, f.session, f.project)
}

func (f telemetryFixture) taskStarted(turn string, started int64) string {
	return fmt.Sprintf(`{"type":"event_msg","payload":{"type":"task_started","turn_id":%q,"started_at":%d,"model_context_window":874547}}`, turn, started)
}

func (f telemetryFixture) taskComplete(turn string, completed int64) string {
	return fmt.Sprintf(`{"type":"event_msg","payload":{"type":"task_complete","turn_id":%q,"completed_at":%d}}`, turn, completed)
}

func (f telemetryFixture) turnContext(turn, model string) string {
	return fmt.Sprintf(`{"type":"turn_context","payload":{"turn_id":%q,"cwd":%q,"model":%q,"effort":"high"}}`, turn, f.project, model)
}

func (f telemetryFixture) tokenLine(input, cached, output int64) string {
	return fmt.Sprintf(`{"type":"token_usage_record","payload":{"thread_token_usage":{"input_tokens":%d,"cached_input_tokens":%d,"output_tokens":%d,"reasoning_output_tokens":0}}}`, input, cached, output)
}

// threeTurnLines is a transcript with a prior unbound turn, the bound turn and
// a later unrelated turn.
func (f telemetryFixture) threeTurnLines() []string {
	return []string{
		f.metaLine(),
		f.taskStarted("turn-one", 1000),
		f.turnContext("turn-one", "gpt-6-luna"),
		f.tokenLine(68641, 45436, 195),
		f.taskComplete("turn-one", 1100),
		f.taskStarted("turn-two", 2000),
		f.turnContext("turn-two", "gpt-6-luna"),
		f.tokenLine(138614, 114690, 368),
		f.taskComplete("turn-two", 2100),
		f.taskStarted("turn-three", 3000),
		f.turnContext("turn-three", "gpt-6-luna"),
		f.tokenLine(200000, 190000, 500),
		f.taskComplete("turn-three", 3100),
	}
}

func (f telemetryFixture) promptEvent(prompt, turn string) []byte {
	return []byte(fmt.Sprintf(`{"hook_event_name":"UserPromptSubmit","session_id":%q,"turn_id":%q,"cwd":%q,"prompt":%q}`, f.session, turn, f.project, prompt))
}

func (f telemetryFixture) hookEvent(name, turn string) []byte {
	return []byte(fmt.Sprintf(`{"hook_event_name":%q,"session_id":%q,"turn_id":%q,"cwd":%q}`, name, f.session, turn, f.project))
}

func (f telemetryFixture) state(t *testing.T) *telemetryState {
	t.Helper()
	state, err := loadTelemetryState(telemetryStateDir(f.home), telemetryProjectHash(f.project))
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	return state
}

func (f telemetryFixture) boundTurn(t *testing.T, turn string) *telemetryTurn {
	t.Helper()
	state := f.state(t)
	for _, sess := range state.Sessions {
		for _, bound := range sess.Turns {
			if bound.TurnID == turn {
				return bound
			}
		}
	}
	return nil
}

func requireInt(t *testing.T, label string, value *int64, want int64) {
	t.Helper()
	if value == nil {
		t.Fatalf("%s is unknown, want %d", label, want)
	}
	if *value != want {
		t.Fatalf("%s is %d, want %d", label, *value, want)
	}
}

func TestTelemetryBindsOnlyTheActivatedTurn(t *testing.T) {
	fixture := newTelemetryFixture(t)
	fixture.writeRollout(t, fixture.threeTurnLines()...)
	if err := OrchestrateObserve(".", fixture.promptEvent("$codex-orchestrator start", "turn-two"), fixture.env); err != nil {
		t.Fatalf("observe: %v", err)
	}
	turn := fixture.boundTurn(t, "turn-two")
	if turn == nil {
		t.Fatalf("the bound turn was not recorded")
	}
	requireInt(t, "bound input", turn.Input, 69973)
	requireInt(t, "bound cached", turn.Cached, 69254)
	requireInt(t, "bound output", turn.Output, 173)
	requireInt(t, "bound total", turn.Total, 70146)
	result, err := OrchestrateReport(".", []byte(`{}`), fixture.env)
	if err != nil {
		t.Fatalf("report: %v", err)
	}
	report := result.(telemetryReport)
	requireInt(t, "report total", report.Totals.TotalTokens, 70146)
	requireInt(t, "report cached", report.Totals.CachedInputTokens, 69254)
	requireInt(t, "report input", report.Totals.InputTokens, 69973)
	if report.Totals.Turns != 1 {
		t.Fatalf("the report counts %d turns, want 1", report.Totals.Turns)
	}
	// The replay of the same event and the later unrelated turn change nothing.
	if err := OrchestrateObserve(".", fixture.promptEvent("$codex-orchestrator start", "turn-two"), fixture.env); err != nil {
		t.Fatalf("observe again: %v", err)
	}
	if err := OrchestrateObserve(".", fixture.hookEvent("Stop", "turn-two"), fixture.env); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if _, err := OrchestrateReconcile(".", []byte(`{}`), fixture.env); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	replay, err := OrchestrateReport(".", []byte(`{}`), fixture.env)
	if err != nil {
		t.Fatalf("report again: %v", err)
	}
	replayed := replay.(telemetryReport)
	requireInt(t, "replayed total", replayed.Totals.TotalTokens, 70146)
	requireInt(t, "replayed cached", replayed.Totals.CachedInputTokens, 69254)
	if replayed.Totals.Turns != 1 {
		t.Fatalf("the replay counts %d turns, want 1", replayed.Totals.Turns)
	}
	if turn := fixture.boundTurn(t, "turn-one"); turn != nil {
		t.Fatalf("the unbound prior turn was recorded")
	}
	if turn := fixture.boundTurn(t, "turn-three"); turn != nil {
		t.Fatalf("the unrelated later turn was recorded")
	}
}

func TestTelemetryMidTurnTailKeepsItsBaseline(t *testing.T) {
	fixture := newTelemetryFixture(t)
	lines := fixture.threeTurnLines()
	fixture.writeRollout(t, lines[:6]...)
	if err := OrchestrateObserve(".", fixture.promptEvent("$codex-orchestrator start", "turn-two"), fixture.env); err != nil {
		t.Fatalf("observe: %v", err)
	}
	partial := fixture.boundTurn(t, "turn-two")
	if partial == nil || partial.Total == nil {
		t.Fatalf("the partial turn was not recorded")
	}
	first := *partial.Total
	fixture.appendRollout(t, lines[6:8]...)
	if err := OrchestrateObserve(".", fixture.hookEvent("PostToolUse", "turn-two"), fixture.env); err != nil {
		t.Fatalf("observe again: %v", err)
	}
	later := fixture.boundTurn(t, "turn-two")
	if later == nil || later.Total == nil {
		t.Fatalf("the turn was lost")
	}
	if *later.Total <= first {
		t.Fatalf("the tail was not measured: %d then %d", first, *later.Total)
	}
	requireInt(t, "tail total", later.Total, 70146)
	requireInt(t, "tail cached", later.Cached, 69254)
}

func TestTelemetryLateStopKeepsTheMeasuredTurn(t *testing.T) {
	fixture := newTelemetryFixture(t)
	fixture.writeRollout(t, fixture.threeTurnLines()...)
	if err := OrchestrateObserve(".", fixture.promptEvent("$codex-orchestrator start", "turn-two"), fixture.env); err != nil {
		t.Fatalf("observe: %v", err)
	}
	if err := OrchestrateObserve(".", fixture.hookEvent("Stop", "turn-two"), fixture.env); err != nil {
		t.Fatalf("stop: %v", err)
	}
	turn := fixture.boundTurn(t, "turn-two")
	if turn == nil {
		t.Fatalf("the bound turn was not recorded")
	}
	if turn.Status != "complete" {
		t.Fatalf("the status is %q, want complete", turn.Status)
	}
	requireInt(t, "total after stop", turn.Total, 70146)
	if turn.Quality == "verified" {
		t.Fatalf("a stop event gave the turn a verified credit")
	}
}

func TestTelemetryNativeChildIsLinkedOnceAndOnlyWhenLinked(t *testing.T) {
	fixture := newTelemetryFixture(t)
	fixture.writeRollout(t, fixture.threeTurnLines()...)
	if err := OrchestrateObserve(".", fixture.promptEvent("$codex-orchestrator start", "turn-two"), fixture.env); err != nil {
		t.Fatalf("observe: %v", err)
	}
	childSession := "01a28060-1111-7222-8333-444444444444"
	childFolder := filepath.Join(fixture.codex, "sessions", "2026", "12", "16")
	childPath := filepath.Join(childFolder, "rollout-2026-12-16T12-05-00-"+childSession+".jsonl")
	child := fmt.Sprintf(`{"type":"session_meta","payload":{"session_id":%q,"parent_thread_id":%q}}`+"\n"+
		`{"type":"event_msg","payload":{"type":"task_started","turn_id":"child-turn","started_at":2200}}`+"\n"+
		`{"type":"token_usage_record","payload":{"thread_token_usage":{"input_tokens":1000,"cached_input_tokens":100,"output_tokens":50}}}`+"\n"+
		`{"type":"event_msg","payload":{"type":"task_complete","turn_id":"child-turn","completed_at":2300}}`+"\n", childSession, fixture.session)
	if err := os.WriteFile(childPath, []byte(child), 0o600); err != nil {
		t.Fatalf("child: %v", err)
	}
	event := []byte(fmt.Sprintf(`{"hook_event_name":"SubagentStart","session_id":%q,"turn_id":"turn-two","cwd":%q,"agent_id":"agent-1","agent_transcript_path":%q}`, fixture.session, fixture.project, childPath))
	if err := OrchestrateObserve(".", event, fixture.env); err != nil {
		t.Fatalf("subagent: %v", err)
	}
	state := fixture.state(t)
	children := 0
	for _, sess := range state.Sessions {
		children += len(sess.Children)
	}
	if children != 1 {
		t.Fatalf("the linked child count is %d, want 1", children)
	}
	// A repeated event counts the same child once.
	if err := OrchestrateObserve(".", event, fixture.env); err != nil {
		t.Fatalf("subagent again: %v", err)
	}
	state = fixture.state(t)
	children = 0
	for _, sess := range state.Sessions {
		children += len(sess.Children)
	}
	if children != 1 {
		t.Fatalf("the repeated child count is %d, want 1", children)
	}
	// A child of another session is excluded.
	otherSession := "01a28060-2222-7222-8333-444444444444"
	otherPath := filepath.Join(childFolder, "rollout-2026-12-16T12-06-00-"+otherSession+".jsonl")
	other := fmt.Sprintf(`{"type":"session_meta","payload":{"session_id":%q,"parent_thread_id":"01a28060-9999-7222-8333-444444444444"}}`+"\n"+
		`{"type":"event_msg","payload":{"type":"task_started","turn_id":"other-turn","started_at":2200}}`+"\n", otherSession)
	if err := os.WriteFile(otherPath, []byte(other), 0o600); err != nil {
		t.Fatalf("other: %v", err)
	}
	unlinked := []byte(fmt.Sprintf(`{"hook_event_name":"SubagentStart","session_id":%q,"turn_id":"turn-two","cwd":%q,"agent_id":"agent-2","agent_transcript_path":%q}`, fixture.session, fixture.project, otherPath))
	if err := OrchestrateObserve(".", unlinked, fixture.env); err != nil {
		t.Fatalf("unlinked: %v", err)
	}
	state = fixture.state(t)
	children = 0
	for _, sess := range state.Sessions {
		children += len(sess.Children)
	}
	if children != 1 {
		t.Fatalf("an unlinked child was counted: %d", children)
	}
	result, err := OrchestrateReport(".", []byte(`{}`), fixture.env)
	if err != nil {
		t.Fatalf("report: %v", err)
	}
	report := result.(telemetryReport)
	if report.Totals.NativeTurns != 1 {
		t.Fatalf("the native turns are %d, want 1", report.Totals.NativeTurns)
	}
	requireInt(t, "native total", report.Totals.TotalTokens, 70146+1050)
}

func TestTelemetryUnactivatedThreadIsNeverPersisted(t *testing.T) {
	fixture := newTelemetryFixture(t)
	fixture.writeRollout(t, fixture.threeTurnLines()...)
	if err := OrchestrateObserve(".", fixture.hookEvent("PostToolUse", "turn-two"), fixture.env); err != nil {
		t.Fatalf("observe: %v", err)
	}
	if err := OrchestrateObserve(".", fixture.promptEvent("please $codex-orchestrator later", "turn-two"), fixture.env); err != nil {
		t.Fatalf("observe: %v", err)
	}
	if _, err := os.Stat(filepath.Join(telemetryStateDir(fixture.home), telemetryProjectHash(fixture.project)+".json")); !os.IsNotExist(err) {
		t.Fatalf("an unactivated thread was persisted")
	}
}

func TestTelemetryDisabledWritesNothing(t *testing.T) {
	fixture := newTelemetryFixture(t)
	fixture.writeRollout(t, fixture.threeTurnLines()...)
	t.Setenv("CODEX_ORCHESTRATOR_TELEMETRY", "off")
	if err := OrchestrateObserve(".", fixture.promptEvent("$codex-orchestrator start", "turn-two"), fixture.env); err != nil {
		t.Fatalf("observe: %v", err)
	}
	if _, err := os.Stat(filepath.Join(telemetryStateDir(fixture.home), telemetryProjectHash(fixture.project)+".json")); !os.IsNotExist(err) {
		t.Fatalf("the disabled observer wrote state")
	}
	result, err := OrchestrateReport(".", []byte(`{}`), fixture.env)
	if err != nil {
		t.Fatalf("report: %v", err)
	}
	if result.(telemetryReport).Totals.Turns != 0 {
		t.Fatalf("the manual report counted a turn")
	}
}

func TestTelemetryKeepsIdentifiersAndTextOutOfTheTelemetry(t *testing.T) {
	fixture := newTelemetryFixture(t)
	fixture.writeRollout(t, fixture.threeTurnLines()...)
	secret := "the secret phrase of the prompt"
	if err := OrchestrateObserve(".", fixture.promptEvent("$codex-orchestrator "+secret, "turn-two"), fixture.env); err != nil {
		t.Fatalf("observe: %v", err)
	}
	result, err := OrchestrateReport(".", []byte(`{}`), fixture.env)
	if err != nil {
		t.Fatalf("report: %v", err)
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	log, err := os.ReadFile(filepath.Join(fixture.home, "telemetry.jsonl"))
	if err != nil {
		t.Fatalf("telemetry: %v", err)
	}
	for _, forbidden := range []string{fixture.project, fixture.session, "turn-two", "turn-one", secret, "$codex-orchestrator"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("the report carries %q", forbidden)
		}
		if strings.Contains(string(log), forbidden) {
			t.Fatalf("the telemetry log carries %q", forbidden)
		}
	}
}

func TestTelemetryConcurrentObservesStayConsistent(t *testing.T) {
	fixture := newTelemetryFixture(t)
	fixture.writeRollout(t, fixture.threeTurnLines()...)
	var group sync.WaitGroup
	for i := 0; i < 8; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			_ = OrchestrateObserve(".", fixture.promptEvent("$codex-orchestrator start", "turn-two"), fixture.env)
		}()
	}
	group.Wait()
	turn := fixture.boundTurn(t, "turn-two")
	if turn == nil {
		t.Fatalf("the bound turn was not recorded")
	}
	requireInt(t, "concurrent total", turn.Total, 70146)
}

const telemetryPriceTableFixture = `PRICE_TABLE_VERSION = "test-2026-12-16"
PRICE_SOURCE = "local test list"
PRICES = {
    "minimax/minimax-m3.1-flash": {
        "uncached": 0.15,
        "cache_read": 0.015,
        "output": 0.60,
        "cache_write": None,
    },
}
`

func TestTelemetryOffloadJoinUsesTheLedgerKeyAndCountsDistinctAttempts(t *testing.T) {
	fixture := newTelemetryFixture(t)
	priceDir := filepath.Join(fixture.codex, "skills", "offload", "scripts")
	if err := os.MkdirAll(priceDir, 0o700); err != nil {
		t.Fatalf("price dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(priceDir, "usage_cost.py"), []byte(telemetryPriceTableFixture), 0o600); err != nil {
		t.Fatalf("price table: %v", err)
	}
	ledger := filepath.Join(fixture.codex, "skill-memories", "offload")
	if err := os.MkdirAll(ledger, 0o700); err != nil {
		t.Fatalf("ledger dir: %v", err)
	}
	handle, err := sql.Open("sqlite", filepath.Join(ledger, "telemetry.sqlite3"))
	if err != nil {
		t.Fatalf("ledger: %v", err)
	}
	defer handle.Close()
	statements := []string{
		`CREATE TABLE offload_leads (turn_id TEXT PRIMARY KEY, role TEXT, day TEXT, engine TEXT, cursor TEXT, usage_status TEXT, input_tokens INTEGER, cached_input_tokens INTEGER, cache_write_input_tokens INTEGER, output_tokens INTEGER, reasoning_output_tokens INTEGER, created_at TEXT, reconciled_at TEXT)`,
		`CREATE TABLE offload_attempts (attempt_key TEXT PRIMARY KEY, role TEXT, day TEXT, turn_id TEXT, engine TEXT, mode TEXT, elapsed_ms INTEGER, exit_code INTEGER, exit_status TEXT, timeout INTEGER, usage_status TEXT, usage_basis TEXT, input_tokens INTEGER, cached_input_tokens INTEGER, cache_write_input_tokens INTEGER, output_tokens INTEGER, reasoning_output_tokens INTEGER, created_at TEXT)`,
		`CREATE TABLE offload_costs (scope_key TEXT PRIMARY KEY, role TEXT, day TEXT, turn_id TEXT, engine TEXT, model TEXT, request_count INTEGER, list_usd REAL, list_known_usd REAL, list_complete INTEGER, actual_usd REAL, actual_source TEXT, scope TEXT, created_at TEXT)`,
		`CREATE TABLE offload_outcomes (scope TEXT, role TEXT, verdict TEXT, label TEXT, task_key TEXT, turn_id TEXT, cohort TEXT, identity TEXT, created_at TEXT, updated_at TEXT, PRIMARY KEY (scope, role))`,
	}
	for _, statement := range statements {
		if _, err := handle.Exec(statement); err != nil {
			t.Fatalf("schema: %v", err)
		}
	}
	thread, turn := "thread-1", "turn-1"
	key := telemetryOffloadKey(thread, turn)
	wantKey := sha256.Sum256([]byte(telemetryHostDigest("codex", thread, turn)))
	if key != hex.EncodeToString(wantKey[:])[:16] {
		t.Fatalf("the ledger key is not the hashed host digest")
	}
	if _, err := handle.Exec(`INSERT INTO offload_attempts (attempt_key, role, turn_id, engine, mode, exit_code, exit_status, usage_status, input_tokens, cached_input_tokens, output_tokens) VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		"attempt-1", "worker", key, "codex", "fresh", 0, "ok", "complete", 1000, 500, 100); err != nil {
		t.Fatalf("attempt: %v", err)
	}
	if _, err := handle.Exec(`INSERT INTO offload_attempts (attempt_key, role, turn_id, engine, mode, exit_code, exit_status, usage_status, input_tokens, cached_input_tokens, output_tokens) VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		"attempt-2", "worker", key, "codex", "resume", 1, "failed", "unknown", nil, nil, nil); err != nil {
		t.Fatalf("attempt: %v", err)
	}
	if _, err := handle.Exec(`INSERT INTO offload_costs (scope_key, role, turn_id, engine, list_usd, list_known_usd, list_complete, actual_usd, actual_source) VALUES (?,?,?,?,?,?,?,?,?)`,
		"attempt-1", "worker", key, "codex", 0.1, 0.1, 1, 0.25, "local charge"); err != nil {
		t.Fatalf("cost: %v", err)
	}
	facts := telemetryOffloadFacts(thread, turn, telemetryCounters{Input: 69973, Cached: 69254, Output: 173, Known: true}, "minimax/minimax-m3.1-flash")
	if facts == nil {
		t.Fatalf("the ledger join found nothing")
	}
	if facts.Attempts != 2 || facts.Failures != 1 || facts.Retries != 0 || facts.Resumed != 1 {
		t.Fatalf("the join counted %d attempts, %d failures, %d retries, %d resumed", facts.Attempts, facts.Failures, facts.Retries, facts.Resumed)
	}
	if facts.Verified != 0 {
		t.Fatalf("an exit code of zero gave a verified credit")
	}
	if facts.BilledUSD == nil || *facts.BilledUSD != 0.25 {
		t.Fatalf("the billed amount is %v, want 0.25", facts.BilledUSD)
	}
	if facts.EstimatedUSD == nil {
		t.Fatalf("the local estimate is unknown")
	}
	want := (719*0.15 + 69254*0.015 + 173*0.60) / 1000000.0
	if diff := *facts.EstimatedUSD - want; diff > 1e-12 || diff < -1e-12 {
		t.Fatalf("the local estimate is %v, want %v", *facts.EstimatedUSD, want)
	}
	if facts.PriceVersion != "test-2026-12-16" {
		t.Fatalf("the price version is %q", facts.PriceVersion)
	}
	if _, err := handle.Exec(`INSERT INTO offload_outcomes (scope, role, verdict, label, turn_id, created_at, updated_at) VALUES (?,?,?,?,?,?,?)`,
		"scope-1", "lead", "accepted", "verified", key, "2026-12-16T00:00:00Z", "2026-12-16T00:00:00Z"); err != nil {
		t.Fatalf("outcome: %v", err)
	}
	accepted := telemetryOffloadFacts(thread, turn, telemetryCounters{Input: 69973, Cached: 69254, Output: 173, Known: true}, "minimax/minimax-m3.1-flash")
	if accepted == nil || accepted.Verified != 1 || accepted.Quality != "verified" {
		t.Fatalf("an accepted verdict did not give credit: %+v", accepted)
	}
	if unknown := telemetryOffloadFacts(thread, "other-turn", telemetryCounters{Known: true}, "minimax/minimax-m3.1-flash"); unknown != nil {
		t.Fatalf("an unknown turn was joined")
	}
}

func TestTelemetryLikeForLikeNeedsTheSameCompleteCostBasis(t *testing.T) {
	actual := telemetryGroup{Project: "p", Kind: "main", Model: "m", CostComplete: true, CostBasis: "actual", QualityComplete: true, ScopeCount: 2, Turns: 2, Verified: 2}
	estimated := telemetryGroup{Project: "p", Kind: "main", Model: "n", CostComplete: true, CostBasis: "estimated", PriceVersion: "v1", QualityComplete: true, ScopeCount: 2, Turns: 2, Verified: 2}
	otherVersion := estimated
	otherVersion.PriceVersion = "v2"
	incomplete := actual
	incomplete.CostComplete = false
	unknownQuality := actual
	unknownQuality.QualityComplete = false
	noScope := actual
	noScope.ScopeCount = 0
	if !telemetryLikeForLike(actual, actual) {
		t.Fatalf("two complete actual groups do not compare")
	}
	if telemetryLikeForLike(actual, estimated) {
		t.Fatalf("an actual amount compared with an estimate")
	}
	if telemetryLikeForLike(estimated, otherVersion) {
		t.Fatalf("estimates of different price lists compared")
	}
	if telemetryLikeForLike(actual, incomplete) {
		t.Fatalf("an incomplete cost compared")
	}
	if telemetryLikeForLike(actual, unknownQuality) {
		t.Fatalf("an unknown quality compared")
	}
	if telemetryLikeForLike(actual, noScope) {
		t.Fatalf("a group without execution scopes compared")
	}
}

func TestTelemetryAutomaticStagingIsInactiveIdempotentAndHonoursOptOut(t *testing.T) {
	fixture := newTelemetryFixture(t)
	fixture.writeRollout(t, fixture.threeTurnLines()...)
	ledger := filepath.Join(fixture.codex, "skill-memories", "offload")
	if err := os.MkdirAll(ledger, 0o700); err != nil {
		t.Fatalf("ledger dir: %v", err)
	}
	handle, err := sql.Open("sqlite", filepath.Join(ledger, "telemetry.sqlite3"))
	if err != nil {
		t.Fatalf("ledger: %v", err)
	}
	defer handle.Close()
	for _, statement := range []string{
		`CREATE TABLE offload_leads (turn_id TEXT PRIMARY KEY, role TEXT, day TEXT, engine TEXT, cursor TEXT, usage_status TEXT, input_tokens INTEGER, cached_input_tokens INTEGER, cache_write_input_tokens INTEGER, output_tokens INTEGER, reasoning_output_tokens INTEGER, created_at TEXT, reconciled_at TEXT)`,
		`CREATE TABLE offload_attempts (attempt_key TEXT PRIMARY KEY, role TEXT, day TEXT, turn_id TEXT, engine TEXT, mode TEXT, elapsed_ms INTEGER, exit_code INTEGER, exit_status TEXT, timeout INTEGER, usage_status TEXT, usage_basis TEXT, input_tokens INTEGER, cached_input_tokens INTEGER, cache_write_input_tokens INTEGER, output_tokens INTEGER, reasoning_output_tokens INTEGER, created_at TEXT)`,
		`CREATE TABLE offload_costs (scope_key TEXT PRIMARY KEY, role TEXT, day TEXT, turn_id TEXT, engine TEXT, model TEXT, request_count INTEGER, list_usd REAL, list_known_usd REAL, list_complete INTEGER, actual_usd REAL, actual_source TEXT, scope TEXT, created_at TEXT)`,
		`CREATE TABLE offload_outcomes (scope TEXT, role TEXT, verdict TEXT, label TEXT, task_key TEXT, turn_id TEXT, cohort TEXT, identity TEXT, created_at TEXT, updated_at TEXT, PRIMARY KEY (scope, role))`,
	} {
		if _, err := handle.Exec(statement); err != nil {
			t.Fatalf("schema: %v", err)
		}
	}
	key := telemetryOffloadKey(fixture.session, "turn-two")
	if _, err := handle.Exec(`INSERT INTO offload_outcomes (scope, role, verdict, label, turn_id, created_at, updated_at) VALUES (?,?,?,?,?,?,?)`,
		"scope-1", "lead", "accepted", "verified", key, "2026-12-16T00:00:00Z", "2026-12-16T00:00:00Z"); err != nil {
		t.Fatalf("outcome: %v", err)
	}
	if err := OrchestrateObserve(".", fixture.promptEvent("$codex-orchestrator start", "turn-two"), fixture.env); err != nil {
		t.Fatalf("observe: %v", err)
	}
	if err := OrchestrateObserve(".", fixture.hookEvent("Stop", "turn-two"), fixture.env); err != nil {
		t.Fatalf("stop: %v", err)
	}
	candidates := filepath.Join(fixture.home, "telemetry", "candidates")
	entries, err := os.ReadDir(candidates)
	if err != nil {
		t.Fatalf("candidates: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("the staged candidates are %d, want 1", len(entries))
	}
	data, err := os.ReadFile(filepath.Join(candidates, entries[0].Name()))
	if err != nil {
		t.Fatalf("candidate: %v", err)
	}
	if !strings.Contains(string(data), `"status": "inactive"`) {
		t.Fatalf("the staged candidate is not inactive")
	}
	// The same stop stages the same candidate once.
	if err := OrchestrateObserve(".", fixture.hookEvent("Stop", "turn-two"), fixture.env); err != nil {
		t.Fatalf("stop again: %v", err)
	}
	entries, err = os.ReadDir(candidates)
	if err != nil {
		t.Fatalf("candidates: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("the staged candidates are %d after a replay, want 1", len(entries))
	}
	// The opt-out writes nothing.
	other := newTelemetryFixture(t)
	other.writeRollout(t, other.threeTurnLines()...)
	t.Setenv("CODEX_ORCHESTRATOR_TELEMETRY", "off")
	if err := OrchestrateObserve(".", other.hookEvent("Stop", "turn-two"), other.env); err != nil {
		t.Fatalf("stop with the opt-out: %v", err)
	}
	if _, err := os.Stat(filepath.Join(other.home, "telemetry", "candidates")); !os.IsNotExist(err) {
		t.Fatalf("the opt-out wrote a candidate")
	}
}
