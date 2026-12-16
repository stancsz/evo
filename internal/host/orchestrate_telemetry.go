package host

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/stancsz/lite-skill/internal/learning"
)

const (
	telemetryStateVersion  = 1
	telemetryMaxSessions   = 64
	telemetryMaxCandidates = 64
	telemetryMaxTurns      = 512
	telemetryLockAttempts  = 200
	telemetryLockDelay     = 25 * time.Millisecond
	telemetryStaleLock     = 30 * time.Second
	telemetryOrchestrator  = "codex-orchestrator"
)

// telemetryCounters is one reading of the token counters of a session.
type telemetryCounters struct {
	Input      int64 `json:"input"`
	Cached     int64 `json:"cached"`
	Output     int64 `json:"output"`
	Reasoning  int64 `json:"reasoning"`
	CacheWrite int64 `json:"cache_write"`
	Known      bool  `json:"known"`
}

// telemetryTurn is one private fact of one bound turn.
type telemetryTurn struct {
	Ordinal       int               `json:"ordinal"`
	Digest        string            `json:"digest"`
	TurnID        string            `json:"turn_id,omitempty"`
	Kind          string            `json:"kind"`
	Role          string            `json:"role,omitempty"`
	ParentSession string            `json:"parent_session,omitempty"`
	ParentTurn    string            `json:"parent_turn,omitempty"`
	AgentID       string            `json:"agent_id,omitempty"`
	Model         string            `json:"model,omitempty"`
	Effort        string            `json:"effort,omitempty"`
	ParentID      string            `json:"parent_id,omitempty"`
	SessionID     string            `json:"session_id,omitempty"`
	Transcript    string            `json:"transcript,omitempty"`
	Status        string            `json:"status"`
	StartUnix     int64             `json:"start_unix"`
	EndUnix       int64             `json:"end_unix"`
	Baseline      telemetryCounters `json:"baseline"`
	BaselineOK    bool              `json:"baseline_ok"`
	Cumulative    telemetryCounters `json:"cumulative"`
	Input         *int64            `json:"input_tokens,omitempty"`
	Cached        *int64            `json:"cached_input_tokens,omitempty"`
	Output        *int64            `json:"output_tokens,omitempty"`
	Reasoning     *int64            `json:"reasoning_output_tokens,omitempty"`
	Fresh         *int64            `json:"fresh_input_tokens,omitempty"`
	Total         *int64            `json:"total_tokens,omitempty"`
	Reuse         *bool             `json:"reuse,omitempty"`
	Offset        int64             `json:"offset"`
	PriorStarts   int               `json:"prior_starts"`
	PriorKnown    bool              `json:"prior_known"`
	CheckPass     int               `json:"check_pass"`
	CheckFail     int               `json:"check_fail"`
	Hooks         map[string]int    `json:"hooks,omitempty"`
	Offload       *telemetryOffload `json:"offload,omitempty"`
	Quality       string            `json:"quality,omitempty"`
	UpdatedAt     time.Time         `json:"updated_at"`
}

// telemetrySession is the private state of one observed session.
type telemetrySession struct {
	Digest     string                    `json:"digest"`
	SessionID  string                    `json:"session_id,omitempty"`
	Transcript string                    `json:"transcript,omitempty"`
	Activated  bool                      `json:"activated"`
	Turns      map[string]*telemetryTurn `json:"turns,omitempty"`
	Children   map[string]*telemetryTurn `json:"children,omitempty"`
	Hooks      map[string]int            `json:"hooks,omitempty"`
	UpdatedAt  time.Time                 `json:"updated_at"`
}

// telemetryState is the private state of one project.
type telemetryState struct {
	Version   int                          `json:"version"`
	Project   string                       `json:"project"`
	Sessions  map[string]*telemetrySession `json:"sessions,omitempty"`
	UpdatedAt time.Time                    `json:"updated_at"`
}

// telemetryTotals is the aggregate of one project.
type telemetryTotals struct {
	Sessions          int      `json:"sessions"`
	Turns             int      `json:"turns"`
	NativeTurns       int      `json:"native_turns"`
	CompletedTurns    int      `json:"completed_turns"`
	RunningTurns      int      `json:"running_turns"`
	InterruptedTurns  int      `json:"interrupted_turns"`
	InputTokens       *int64   `json:"input_tokens"`
	CachedInputTokens *int64   `json:"cached_input_tokens"`
	FreshInputTokens  *int64   `json:"fresh_input_tokens"`
	ReasoningTokens   *int64   `json:"reasoning_tokens"`
	OutputTokens      *int64   `json:"output_tokens"`
	TotalTokens       *int64   `json:"total_tokens"`
	BilledUSD         *float64 `json:"billed_usd"`
	EstimatedUSD      *float64 `json:"estimated_usd"`
	PriceVersion      string   `json:"price_version,omitempty"`
	ObservedMs        int64    `json:"observed_ms"`
	Coverage          string   `json:"coverage"`
	Quality           string   `json:"quality"`
	Model             string   `json:"model,omitempty"`
}

// telemetrySource is one per-source detail of a report.
type telemetrySource struct {
	Source            string   `json:"source"`
	Turns             int      `json:"turns"`
	Completed         int      `json:"completed"`
	Running           int      `json:"running"`
	Attempts          int      `json:"attempts"`
	Retries           int      `json:"retries"`
	Failures          int      `json:"failures"`
	Verified          int      `json:"verified"`
	Subagents         int      `json:"subagents"`
	InputTokens       *int64   `json:"input_tokens"`
	CachedInputTokens *int64   `json:"cached_input_tokens"`
	FreshInputTokens  *int64   `json:"fresh_input_tokens"`
	ReasoningTokens   *int64   `json:"reasoning_tokens"`
	OutputTokens      *int64   `json:"output_tokens"`
	TotalTokens       *int64   `json:"total_tokens"`
	BilledUSD         *float64 `json:"billed_usd"`
	EstimatedUSD      *float64 `json:"estimated_usd"`
	ObservedMs        int64    `json:"observed_ms"`
	Coverage          string   `json:"coverage"`
	Quality           string   `json:"quality"`
	Model             string   `json:"model,omitempty"`
	CheckPass         int      `json:"check_pass"`
	CheckFail         int      `json:"check_fail"`
	Events            int      `json:"events,omitempty"`
}

// telemetryGroup is one comparable group of turns.
type telemetryGroup struct {
	Project         string   `json:"project,omitempty"`
	Kind            string   `json:"kind,omitempty"`
	Model           string   `json:"model"`
	Effort          string   `json:"effort"`
	Turns           int      `json:"turns"`
	Verified        int      `json:"verified"`
	Failed          int      `json:"failed"`
	TotalTokens     *int64   `json:"total_tokens"`
	BilledUSD       *float64 `json:"billed_usd"`
	EstimatedUSD    *float64 `json:"estimated_usd"`
	Quality         string   `json:"quality"`
	CostComplete    bool     `json:"cost_complete"`
	CostBasis       string   `json:"cost_basis,omitempty"`
	PriceVersion    string   `json:"price_version,omitempty"`
	QualityComplete bool     `json:"quality_complete"`
	ScopeCount      int      `json:"scope_count"`
}

// telemetryReport is the answer of report, reconcile, learn and evaluate.
type telemetryReport struct {
	Action      string                    `json:"action"`
	Totals      telemetryTotals           `json:"totals"`
	Sources     []telemetrySource         `json:"sources"`
	Groups      []telemetryGroup          `json:"groups,omitempty"`
	Candidates  []telemetryCandidateView  `json:"candidates,omitempty"`
	Evaluations []telemetryEvaluationView `json:"evaluations,omitempty"`
	Activated   bool                      `json:"activated"`
	Note        string                    `json:"note"`
}

// telemetryCandidateView is one learning candidate.
type telemetryCandidateView struct {
	Index        int      `json:"index"`
	Model        string   `json:"model"`
	Effort       string   `json:"effort"`
	Turns        int      `json:"turns"`
	Verified     int      `json:"verified"`
	Failed       int      `json:"failed"`
	TotalTokens  *int64   `json:"total_tokens"`
	BilledUSD    *float64 `json:"billed_usd"`
	EstimatedUSD *float64 `json:"estimated_usd"`
	Comparable   bool     `json:"comparable"`
}

// telemetryEvaluationView is the replay of one candidate.
type telemetryEvaluationView struct {
	Index                      int      `json:"index"`
	Model                      string   `json:"model"`
	Effort                     string   `json:"effort"`
	Verdict                    string   `json:"verdict"`
	ComparableGroups           int      `json:"comparable_groups"`
	Verified                   int      `json:"verified"`
	Failed                     int      `json:"failed"`
	VerifiedPerDollar          *float64 `json:"verified_per_dollar,omitempty"`
	EstimatedVerifiedPerDollar *float64 `json:"estimated_verified_per_dollar,omitempty"`
	Note                       string   `json:"note"`
}

// telemetryOffload is the joined view of the local Offload ledger.
type telemetryOffload struct {
	Matched           bool     `json:"matched"`
	Lead              bool     `json:"lead"`
	Attempts          int      `json:"attempts"`
	Retries           int      `json:"retries"`
	Failures          int      `json:"failures"`
	Verified          int      `json:"verified"`
	Resumed           int      `json:"resumed"`
	CostComplete      bool     `json:"cost_complete"`
	CostRows          int      `json:"cost_rows"`
	CostCompleteRows  int      `json:"cost_complete_rows"`
	CostBasis         string   `json:"cost_basis,omitempty"`
	InputTokens       *int64   `json:"input_tokens,omitempty"`
	CachedInputTokens *int64   `json:"cached_input_tokens,omitempty"`
	OutputTokens      *int64   `json:"output_tokens,omitempty"`
	BilledUSD         *float64 `json:"billed_usd,omitempty"`
	EstimatedUSD      *float64 `json:"estimated_usd,omitempty"`
	PriceVersion      string   `json:"price_version,omitempty"`
	Coverage          string   `json:"coverage"`
	Quality           string   `json:"quality"`
	Verdict           string   `json:"verdict,omitempty"`
	Label             string   `json:"label,omitempty"`
}

// telemetryEvent is the minimal view of one Codex hook payload.
type telemetryEvent struct {
	Name           string
	Session        string
	Turn           string
	Project        string
	Prompt         string
	Tool           string
	Agent          string
	AgentPath      string
	TranscriptPath string
	input          map[string]any
}

// telemetryEnabled reports whether automatic local telemetry may run.
func telemetryEnabled() bool {
	return !strings.EqualFold(strings.TrimSpace(os.Getenv("CODEX_ORCHESTRATOR_TELEMETRY")), "off")
}

// telemetryHome resolves the private home of the telemetry store.
func telemetryHome(env OrchestratorEnv) (string, error) {
	home := strings.TrimSpace(env.Home)
	if home == "" {
		home = strings.TrimSpace(os.Getenv("LITE_SKILL_HOME"))
	}
	if home == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		home = filepath.Join(base, "lite-skill", telemetryOrchestrator)
	}
	if !filepath.IsAbs(home) {
		absolute, err := filepath.Abs(home)
		if err != nil {
			return "", err
		}
		home = absolute
	}
	if err := ensureDirNoSymlinks(home); err != nil {
		return "", err
	}
	info, err := os.Lstat(home)
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return "", errors.New("state home must be a private real directory")
	}
	return home, nil
}

// telemetryStateDir is the private directory of the telemetry state.
func telemetryStateDir(home string) string {
	return filepath.Join(home, "telemetry", "state")
}

// telemetryDigest is the private digest of one value.
func telemetryDigest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:8])
}

// telemetryProjectHash is the private name of one project.
func telemetryProjectHash(project string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(project)))
	return hex.EncodeToString(sum[:8])
}

// withTelemetryLock holds the private lock of one project.
func withTelemetryLock(dir, hash string, fn func() error) error {
	if err := ensureDirNoSymlinks(dir); err != nil {
		return err
	}
	lockPath := filepath.Join(dir, hash+".lock")
	for attempt := 0; attempt < telemetryLockAttempts; attempt++ {
		handle, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			fmt.Fprintf(handle, "%d\n", os.Getpid())
			handle.Close()
			defer os.Remove(lockPath)
			return fn()
		}
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		if attempt > 0 && attempt%8 == 0 {
			if info, statErr := os.Stat(lockPath); statErr == nil && time.Since(info.ModTime()) > telemetryStaleLock {
				os.Remove(lockPath)
				continue
			}
		}
		time.Sleep(telemetryLockDelay)
	}
	return errors.New("telemetry state is locked by another writer")
}

// loadTelemetryState reads the private state of one project.
func loadTelemetryState(dir, hash string) (*telemetryState, error) {
	data, err := readRegularNoSymlink(dir, hash+".json", 16<<20)
	if errors.Is(err, os.ErrNotExist) {
		return &telemetryState{Version: telemetryStateVersion, Sessions: map[string]*telemetrySession{}}, nil
	}
	if err != nil {
		return nil, err
	}
	var state telemetryState
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, fmt.Errorf("decode telemetry state: %w", err)
	}
	if state.Version != telemetryStateVersion {
		return &telemetryState{Version: telemetryStateVersion, Sessions: map[string]*telemetrySession{}}, nil
	}
	if state.Sessions == nil {
		state.Sessions = map[string]*telemetrySession{}
	}
	return &state, nil
}

// saveTelemetryState writes the private state of one project atomically.
func saveTelemetryState(dir, hash string, state *telemetryState) error {
	state.Version = telemetryStateVersion
	state.UpdatedAt = time.Now().UTC()
	return writeJSONAtomic(dir, hash+".json", state, true)
}

// telemetryOrchestratorPrompt reports whether a prompt is an exact initial
// orchestrator invocation. A quoted or mentioned name is not an invocation.
// telemetryOrchestratorPrompt reports whether a prompt is an exact initial
// orchestrator invocation. A quoted or mentioned name is not an invocation.
func telemetryOrchestratorPrompt(prompt string) bool {
	trimmed := strings.TrimSpace(prompt)
	if trimmed == "" {
		return false
	}
	name := "$" + telemetryOrchestrator
	if strings.HasPrefix(trimmed, name) {
		rest := trimmed[len(name):]
		if rest == "" {
			return true
		}
		first, _ := utf8.DecodeRuneInString(rest)
		if unicode.IsSpace(first) {
			return true
		}
	}
	// The markdown skill invocation names the same skill by its file.
	link := "[" + name + "]("
	if !strings.HasPrefix(trimmed, link) {
		return false
	}
	closing := strings.Index(trimmed, ")")
	if closing < 0 {
		return false
	}
	target := trimmed[len(link):closing]
	if !strings.HasSuffix(target, "/"+telemetryOrchestrator+"/SKILL.md") {
		return false
	}
	rest := trimmed[closing+1:]
	if rest == "" {
		return true
	}
	first, _ := utf8.DecodeRuneInString(rest)
	return unicode.IsSpace(first)
}

// parseTelemetryEvent reads the minimal view of one Codex hook payload.
func parseTelemetryEvent(raw []byte) (telemetryEvent, error) {
	event := telemetryEvent{}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return event, errors.New("event payload is empty")
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(trimmed), &payload); err != nil {
		return event, errors.New("event payload is not a JSON object")
	}
	if payload == nil {
		return event, errors.New("event payload is not a JSON object")
	}
	name, ok := orchestratorEventField(payload, "hook_event_name", "hookEventName", "event_name", "eventName", "event")
	if !ok {
		return event, errors.New("event payload does not name an event")
	}
	event.Name = name
	event.Session, _ = orchestratorEventField(payload, "session_id", "sessionId", "session")
	event.Turn, _ = orchestratorEventField(payload, "turn_id", "turnId", "turn")
	event.Project, _ = orchestratorEventField(payload, "cwd", "working_directory", "workingDirectory", "workspace_root", "workspaceRoot")
	event.Prompt, _ = orchestratorEventField(payload, "prompt", "user_prompt", "userPrompt", "message", "text")
	event.Tool, _ = orchestratorEventField(payload, "tool_name", "toolName", "tool")
	event.Agent, _ = orchestratorEventField(payload, "agent_id", "agentId", "subagent_id", "subagentId")
	event.AgentPath, _ = orchestratorEventField(payload, "agent_transcript_path", "agentTranscriptPath")
	event.TranscriptPath, _ = orchestratorEventField(payload, "transcript_path", "transcriptPath")
	for _, key := range []string{"tool_input", "toolInput", "input", "arguments", "parameters"} {
		value, ok := payload[key]
		if !ok {
			continue
		}
		if object, ok := value.(map[string]any); ok {
			event.input = object
			break
		}
		if text, ok := value.(string); ok {
			var object map[string]any
			if err := json.Unmarshal([]byte(text), &object); err == nil {
				event.input = object
				break
			}
		}
	}
	return event, nil
}

// telemetryProjectOf resolves the project of one event.
func telemetryProjectOf(event telemetryEvent, env OrchestratorEnv) string {
	candidate := strings.TrimSpace(event.Project)
	if candidate == "" {
		candidate = strings.TrimSpace(env.Project)
	}
	if candidate == "" || !filepath.IsAbs(candidate) {
		return ""
	}
	return filepath.Clean(candidate)
}

// OrchestrateObserve records one Codex hook event. It never fails the host:
// a broken event is ignored and the caller still prints an empty object.
func OrchestrateObserve(root string, raw []byte, env OrchestratorEnv) error {
	if !telemetryEnabled() {
		return nil
	}
	event, err := parseTelemetryEvent(raw)
	if err != nil {
		return nil
	}
	switch event.Name {
	case "UserPromptSubmit", "SubagentStart", "SubagentStop", "PostToolUse", "Stop", "Interrupt":
	default:
		return nil
	}
	home, err := telemetryHome(env)
	if err != nil {
		return nil
	}
	project := telemetryProjectOf(event, env)
	if project == "" {
		return nil
	}
	session := strings.TrimSpace(event.Session)
	if session == "" {
		session = strings.TrimSpace(os.Getenv("CODEX_THREAD_ID"))
	}
	if session == "" {
		return nil
	}
	dir := telemetryStateDir(home)
	hash := telemetryProjectHash(project)
	err = withTelemetryLock(dir, hash, func() error {
		state, err := loadTelemetryState(dir, hash)
		if err != nil {
			return err
		}
		state.Project = project
		key := telemetryDigest(session)
		sess := state.Sessions[key]
		if sess == nil {
			sess = &telemetrySession{Digest: key, SessionID: session, Turns: map[string]*telemetryTurn{}, Children: map[string]*telemetryTurn{}, Hooks: map[string]int{}}
			state.Sessions[key] = sess
		}
		if sess.Turns == nil {
			sess.Turns = map[string]*telemetryTurn{}
		}
		if sess.Children == nil {
			sess.Children = map[string]*telemetryTurn{}
		}
		if sess.Hooks == nil {
			sess.Hooks = map[string]int{}
		}
		switch event.Name {
		case "UserPromptSubmit":
			// A prompt without a turn binds nothing, and only the exact
			// initial invocation of the orchestrator activates a thread.
			if event.Turn == "" || !telemetryOrchestratorPrompt(event.Prompt) {
				return nil
			}
			path, ok := telemetryTrustedTranscript(session, event.TranscriptPath)
			if !ok {
				return nil
			}
			sess.Activated = true
			sess.Transcript = path
			telemetryBindTurn(sess, event.Turn, path)
			sess.Hooks[event.Name]++
		case "SubagentStart", "SubagentStop":
			if !sess.Activated {
				return nil
			}
			if !telemetryLinkChild(sess, event) {
				return nil
			}
			sess.Hooks[event.Name]++
		default:
			if !sess.Activated {
				return nil
			}
			sess.Hooks[event.Name]++
			telemetryRefreshTurn(sess, event)
		}
		sess.UpdatedAt = time.Now().UTC()
		if err := saveTelemetryState(dir, hash, state); err != nil {
			return err
		}
		telemetryWriteEventRecord(home, sess, event)
		return nil
	})
	// The learning of a stopped turn runs after the lock is released, so the
	// fresh outcome lookup never blocks and never reads recursively.
	if err == nil && (event.Name == "Stop" || event.Name == "Interrupt") {
		telemetryAutoStage(home, project)
	}
	return err
}

// telemetryAutoStage stages the verified outcomes of one project as inactive
// candidates. It never activates a candidate, it never writes when the
// telemetry is off, and it stages the same candidate once.
func telemetryAutoStage(home, project string) int {
	if !telemetryEnabled() {
		return 0
	}
	dir := telemetryStateDir(home)
	hash := telemetryProjectHash(project)
	state, err := loadTelemetryState(dir, hash)
	if err != nil {
		return 0
	}
	staged := 0
	for _, sess := range state.Sessions {
		for _, turn := range sess.Turns {
			if staged >= telemetryMaxCandidates {
				return staged
			}
			if turn.TurnID == "" || sess.SessionID == "" {
				continue
			}
			counters := telemetryCounters{}
			if turn.Input != nil && turn.Cached != nil && turn.Output != nil {
				counters = telemetryCounters{Input: *turn.Input, Cached: *turn.Cached, Output: *turn.Output, Known: true}
			}
			facts := telemetryOffloadFacts(sess.SessionID, turn.TurnID, counters, turn.Model)
			if facts == nil || facts.Verified == 0 {
				continue
			}
			telemetryStoreCandidate(home, telemetryCandidateView{
				Model:        turn.Model,
				Effort:       turn.Effort,
				Turns:        1,
				Verified:     facts.Verified,
				Failed:       facts.Failures,
				TotalTokens:  turn.Total,
				BilledUSD:    facts.BilledUSD,
				EstimatedUSD: facts.EstimatedUSD,
			})
			staged++
		}
	}
	return staged
}

// telemetryBindTurn binds one turn of one session and reads its delta. The
// reading starts at the turn, so the history before it is the baseline and
// never a usage.
func telemetryBindTurn(sess *telemetrySession, turnID, path string) *telemetryTurn {
	digest := telemetryDigest(turnID)
	turn := sess.Turns[digest]
	if turn == nil {
		turn = &telemetryTurn{Ordinal: len(sess.Turns) + 1, Digest: digest, TurnID: turnID, Kind: "main", Status: "running", Hooks: map[string]int{}}
		sess.Turns[digest] = turn
	}
	turn.Transcript = path
	scan, err := telemetryScanTurn(path, turnID, 0, telemetryCounters{}, false, telemetryCounters{})
	if err != nil {
		return turn
	}
	if scan.BaselineOK {
		turn.Baseline = scan.Baseline
		turn.BaselineOK = true
	}
	if scan.PriorKnown {
		turn.PriorStarts = scan.PriorStarts
		turn.PriorKnown = true
	}
	if scan.StartUnix > 0 {
		turn.StartUnix = scan.StartUnix
	}
	if scan.EndUnix > 0 {
		turn.EndUnix = scan.EndUnix
	}
	turn.Cumulative = scan.Cumulative
	turn.Offset = scan.Offset
	if scan.Complete {
		turn.Status = "complete"
	}
	telemetryApplyDelta(turn)
	turn.UpdatedAt = time.Now().UTC()
	return turn
}

// telemetryRefreshTurn refreshes the bound turn of one session. A partial
// tail keeps its baseline, so a later call still measures the same turn.
// telemetryRefreshTurn refreshes the bound turn of one session. A turn that
// the event does not name is never refreshed: an event of a later turn on the
// same session never touches the bound turn.
func telemetryRefreshTurn(sess *telemetrySession, event telemetryEvent) {
	var turn *telemetryTurn
	if strings.TrimSpace(event.Turn) != "" {
		turn = sess.Turns[telemetryDigest(event.Turn)]
		if turn == nil {
			// The event names a turn that is not bound here.
			return
		}
	} else if len(sess.Turns) == 1 {
		for _, candidate := range sess.Turns {
			turn = candidate
		}
	}
	if turn == nil {
		return
	}
	if turn.Hooks == nil {
		turn.Hooks = map[string]int{}
	}
	turn.Hooks[event.Name]++
	if event.Name == "PostToolUse" {
		telemetryRecordCheck(turn, event)
	}
	path := turn.Transcript
	if path == "" {
		path = sess.Transcript
	}
	if path != "" && turn.Status != "complete" {
		scan, err := telemetryScanTurn(path, turn.TurnID, turn.Offset, turn.Baseline, turn.BaselineOK, turn.Cumulative)
		if err == nil && scan.Found {
			if scan.BaselineOK {
				turn.Baseline = scan.Baseline
				turn.BaselineOK = true
			}
			if scan.PriorKnown {
				turn.PriorStarts = scan.PriorStarts
				turn.PriorKnown = true
			}
			turn.Cumulative = scan.Cumulative
			turn.Offset = scan.Offset
			if scan.StartUnix > 0 {
				turn.StartUnix = scan.StartUnix
			}
			if scan.Complete {
				turn.Status = "complete"
				if scan.EndUnix > 0 {
					turn.EndUnix = scan.EndUnix
				}
			}
		}
	}
	switch event.Name {
	case "Stop":
		if turn.Status == "running" {
			turn.Status = "complete"
		}
	case "Interrupt":
		if turn.Status == "running" {
			turn.Status = "interrupted"
		}
	}
	telemetryApplyDelta(turn)
	turn.UpdatedAt = time.Now().UTC()
}

// telemetryRecordCheck records the exit of one tool call as a check. A check
// is separate from the delivery of the turn and never carries raw text.
func telemetryRecordCheck(turn *telemetryTurn, event telemetryEvent) {
	code, ok := orchestratorNumericField(event.input, "exit_code", "exitCode", "status_code", "statusCode", "return_code", "returnCode")
	if !ok {
		return
	}
	if code == 0 {
		turn.CheckPass++
		return
	}
	turn.CheckFail++
}

// telemetryLinkChild links one native child turn to the parent turn. A child
// that the transcript does not name as a child of this session is excluded.
// telemetryLinkChild links one native child turn to the parent turn. The path
// is validated before it is opened, the child names its parent in its own
// transcript, and the agent must be the one that the host reported.
func telemetryLinkChild(sess *telemetrySession, event telemetryEvent) bool {
	if strings.TrimSpace(event.AgentPath) == "" || strings.TrimSpace(event.Agent) == "" {
		return false
	}
	root := telemetryCodexRoot()
	name := filepath.Base(filepath.Clean(event.AgentPath))
	childSession := telemetryTranscriptSessionID(name)
	if childSession == "" {
		return false
	}
	if !telemetryTrustedTranscriptPath(root, event.AgentPath, "-"+childSession+".jsonl") {
		return false
	}
	head, err := telemetryTranscriptHead(event.AgentPath)
	if err != nil {
		return false
	}
	if head.SessionID != childSession {
		return false
	}
	if head.ParentID == "" || head.ParentID != sess.SessionID {
		// An unlinked child never enters the totals.
		return false
	}
	if head.AgentID != "" && head.AgentID != event.Agent {
		return false
	}
	parentTurn := sess.Turns[telemetryDigest(event.Turn)]
	parentStart := int64(0)
	if parentTurn != nil {
		parentStart = parentTurn.StartUnix
	}
	childTurn, ok := telemetryChildTurn(event.AgentPath, event.Turn, parentStart)
	if !ok {
		return false
	}
	scan, err := telemetryScanTurn(event.AgentPath, childTurn, 0, telemetryCounters{}, false, telemetryCounters{})
	if err != nil || !scan.Found || scan.TurnID == "" {
		return false
	}
	digest := telemetryDigest(childSession + "|" + scan.TurnID)
	child := sess.Children[digest]
	if child == nil {
		child = &telemetryTurn{Ordinal: len(sess.Children) + 1, Digest: digest, Kind: "native", Status: "running", Hooks: map[string]int{}}
		sess.Children[digest] = child
	}
	child.TurnID = scan.TurnID
	child.ParentSession = sess.SessionID
	child.ParentTurn = event.Turn
	child.AgentID = event.Agent
	child.Transcript = event.AgentPath
	child.Role = "native"
	if scan.BaselineOK {
		child.Baseline = scan.Baseline
		child.BaselineOK = true
	}
	if scan.PriorKnown {
		child.PriorStarts = scan.PriorStarts
		child.PriorKnown = true
	}
	if scan.StartUnix > 0 {
		child.StartUnix = scan.StartUnix
	}
	if scan.EndUnix > 0 {
		child.EndUnix = scan.EndUnix
	}
	child.Cumulative = scan.Cumulative
	child.Offset = scan.Offset
	if scan.Complete {
		child.Status = "complete"
	}
	telemetryApplyDelta(child)
	child.UpdatedAt = time.Now().UTC()
	return true
}

// telemetryTranscriptHead reads the identity of one transcript.
func telemetryTranscriptHead(path string) (telemetryTurn, error) {
	head := telemetryTurn{}
	handle, err := os.Open(path)
	if err != nil {
		return head, err
	}
	defer handle.Close()
	reader := bufio.NewReaderSize(handle, 1<<20)
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return head, nil
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		var record map[string]any
		if err := json.Unmarshal([]byte(trimmed), &record); err != nil {
			continue
		}
		kind, _ := orchestratorEventField(record, "type")
		if kind != "session_meta" {
			continue
		}
		payload := orchestratorNestedPayloadMap(record)
		if payload == nil {
			continue
		}
		head.TurnID, _ = orchestratorEventField(payload, "session_id", "id")
		head.ParentID, _ = orchestratorEventField(payload, "parent_thread_id", "parent_threadId", "parent_session_id")
		head.SessionID = head.TurnID
		return head, nil
	}
}

// telemetryFilter is the optional project filter of the read-only actions.
type telemetryFilter struct {
	Project string
}

// decodeTelemetryFilter reads the optional project filter of one action.
func decodeTelemetryFilter(raw []byte) (telemetryFilter, error) {
	filter := telemetryFilter{}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return filter, nil
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(trimmed), &payload); err != nil {
		return filter, errors.New("input is not a JSON object")
	}
	if payload == nil {
		return filter, nil
	}
	project, ok := orchestratorEventField(payload, "project", "project_root", "projectRoot", "cwd")
	if !ok {
		return filter, nil
	}
	project = strings.TrimSpace(project)
	if project == "" {
		return filter, nil
	}
	if !filepath.IsAbs(project) {
		return filter, errors.New("project must be an absolute path")
	}
	filter.Project = filepath.Clean(project)
	return filter, nil
}

// telemetryProjects lists the projects of the private state.
func telemetryProjects(home string) ([]string, error) {
	dir := telemetryStateDir(home)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	projects := []string{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := readRegularNoSymlink(dir, entry.Name(), 16<<20)
		if err != nil {
			continue
		}
		var state telemetryState
		if err := json.Unmarshal(data, &state); err != nil {
			continue
		}
		if strings.TrimSpace(state.Project) != "" {
			projects = append(projects, state.Project)
		}
	}
	sort.Strings(projects)
	return projects, nil
}

// OrchestrateReconcile refreshes the bound turns of every known session.
func OrchestrateReconcile(root string, raw []byte, env OrchestratorEnv) (any, error) {
	home, err := telemetryHome(env)
	if err != nil {
		return nil, err
	}
	filter, err := decodeTelemetryFilter(raw)
	if err != nil {
		return nil, err
	}
	projects, err := telemetryProjects(home)
	if err != nil {
		return nil, err
	}
	refreshed := 0
	for _, project := range projects {
		if filter.Project != "" && project != filter.Project {
			continue
		}
		count, err := telemetryReconcileProject(home, project)
		if err != nil {
			continue
		}
		refreshed += count
		// The learning of a reconciled turn runs after the lock is released.
		telemetryAutoStage(home, project)
	}
	report, err := OrchestrateReport(root, raw, env)
	if err != nil {
		return nil, err
	}
	result, ok := report.(telemetryReport)
	if !ok {
		return report, nil
	}
	result.Action = "reconcile"
	result.Note = fmt.Sprintf("refreshed %d bound turns from the local transcripts", refreshed)
	return result, nil
}

// telemetryReconcileProject refreshes every bound turn of one project.
func telemetryReconcileProject(home, project string) (int, error) {
	dir := telemetryStateDir(home)
	hash := telemetryProjectHash(project)
	count := 0
	err := withTelemetryLock(dir, hash, func() error {
		state, err := loadTelemetryState(dir, hash)
		if err != nil {
			return err
		}
		for _, sess := range state.Sessions {
			if !sess.Activated {
				continue
			}
			for _, turn := range sess.Turns {
				before := turn.Offset
				telemetryRefreshTurn(sess, telemetryEvent{Name: "PostToolUse", Turn: turn.TurnID})
				if turn.Offset != before {
					count++
				}
			}
			for _, child := range sess.Children {
				before := child.Offset
				telemetryRefreshChild(child)
				if child.Offset != before {
					count++
				}
			}
		}
		state.Project = project
		return saveTelemetryState(dir, hash, state)
	})
	return count, err
}

// telemetryRefreshChild refreshes the counters of one native child.
func telemetryRefreshChild(child *telemetryTurn) {
	if child.Transcript == "" || child.TurnID == "" {
		return
	}
	scan, err := telemetryScanTurn(child.Transcript, child.TurnID, child.Offset, child.Baseline, child.BaselineOK, child.Cumulative)
	if err != nil || !scan.Found {
		return
	}
	if scan.BaselineOK {
		child.Baseline = scan.Baseline
		child.BaselineOK = true
	}
	child.Cumulative = scan.Cumulative
	child.Offset = scan.Offset
	if scan.Complete {
		child.Status = "complete"
	}
	telemetryApplyDelta(child)
}

// OrchestrateReport answers the totals and the per-source details.
func OrchestrateReport(root string, raw []byte, env OrchestratorEnv) (any, error) {
	home, err := telemetryHome(env)
	if err != nil {
		return nil, err
	}
	filter, err := decodeTelemetryFilter(raw)
	if err != nil {
		return nil, err
	}
	projects, err := telemetryProjects(home)
	if err != nil {
		return nil, err
	}
	report := telemetryReport{Action: "report", Note: "local facts only; no identifier, path or raw text is reported"}
	report.Totals.Coverage = "unknown"
	report.Totals.Quality = "unknown"
	for _, project := range projects {
		if filter.Project != "" && project != filter.Project {
			continue
		}
		state, err := loadTelemetryState(telemetryStateDir(home), telemetryProjectHash(project))
		if err != nil {
			continue
		}
		telemetryMergeReport(&report, state)
	}
	report.Sources = telemetryOrderSources(report.Sources)
	report.Groups = telemetryOrderGroups(report.Groups)
	return report, nil
}

// telemetryMergeReport adds one project to the answer.
func telemetryMergeReport(report *telemetryReport, state *telemetryState) {
	project := state.Project
	sessions := 0
	mainTurns, nativeTurns := 0, 0
	completed, running, interrupted := 0, 0, 0
	var mainInput, mainCached, mainOutput, mainTotal int64
	var nativeInput, nativeCached, nativeOutput, nativeTotal int64
	var mainFresh, mainReasoning, nativeFresh, nativeReasoning int64
	var observed int64
	mainModel, nativeModel := "", ""
	known, unknown := 0, 0
	attempts, retries, failures, verified := 0, 0, 0, 0
	var billed, estimated *float64
	priceVersion := ""
	events := 0
	groups := map[string]*telemetryGroup{}
	for _, sess := range state.Sessions {
		if !sess.Activated {
			continue
		}
		sessions++
		for _, count := range sess.Hooks {
			events += count
		}
		for _, turn := range sess.Turns {
			mainTurns++
			switch turn.Status {
			case "complete":
				completed++
			case "interrupted":
				interrupted++
			default:
				running++
			}
			if turn.Total != nil && turn.Input != nil && turn.Cached != nil && turn.Output != nil {
				known++
				mainInput += *turn.Input
				mainCached += *turn.Cached
				mainOutput += *turn.Output
				mainTotal += *turn.Total
				if turn.Fresh != nil {
					mainFresh += *turn.Fresh
				}
				if turn.Reasoning != nil {
					mainReasoning += *turn.Reasoning
				}
				if turn.EndUnix > turn.StartUnix {
					observed += (turn.EndUnix - turn.StartUnix) * 1000
				}
				if mainModel == "" {
					mainModel = turn.Model
				}
			} else {
				unknown++
			}
			telemetryJoinOffload(sess, turn)
			if turn.Offload != nil {
				attempts += turn.Offload.Attempts
				retries += turn.Offload.Retries
				failures += turn.Offload.Failures
				verified += turn.Offload.Verified
				if turn.Offload.BilledUSD != nil {
					billed = telemetryAddUSD(billed, *turn.Offload.BilledUSD)
				}
				if turn.Offload.EstimatedUSD != nil {
					estimated = telemetryAddUSD(estimated, *turn.Offload.EstimatedUSD)
					if turn.Offload.PriceVersion != "" {
						priceVersion = turn.Offload.PriceVersion
					}
				}
			}
			telemetryAddGroup(groups, turn, project)
		}
		for _, child := range sess.Children {
			nativeTurns++
			if child.Total != nil && child.Input != nil && child.Cached != nil && child.Output != nil {
				known++
				nativeInput += *child.Input
				nativeCached += *child.Cached
				nativeOutput += *child.Output
				nativeTotal += *child.Total
				if child.Fresh != nil {
					nativeFresh += *child.Fresh
				}
				if child.Reasoning != nil {
					nativeReasoning += *child.Reasoning
				}
				if child.EndUnix > child.StartUnix {
					observed += (child.EndUnix - child.StartUnix) * 1000
				}
				if nativeModel == "" {
					nativeModel = child.Model
				}
			} else {
				unknown++
			}
			telemetryAddGroup(groups, child, project)
		}
	}
	coverage := "unknown"
	if known > 0 && unknown == 0 {
		coverage = "complete"
	} else if known > 0 {
		coverage = "partial"
	}
	quality := "unknown"
	switch {
	case verified > 0 && failures > 0:
		quality = "mixed"
	case failures > 0:
		quality = "failed"
	case verified > 0:
		quality = "verified"
	}
	report.Totals.Sessions += sessions
	report.Totals.Turns += mainTurns
	report.Totals.NativeTurns += nativeTurns
	report.Totals.CompletedTurns += completed
	report.Totals.RunningTurns += running
	report.Totals.InterruptedTurns += interrupted
	if known > 0 {
		report.Totals.InputTokens = telemetryAddInt(report.Totals.InputTokens, mainInput+nativeInput)
		report.Totals.CachedInputTokens = telemetryAddInt(report.Totals.CachedInputTokens, mainCached+nativeCached)
		report.Totals.OutputTokens = telemetryAddInt(report.Totals.OutputTokens, mainOutput+nativeOutput)
		report.Totals.TotalTokens = telemetryAddInt(report.Totals.TotalTokens, mainTotal+nativeTotal)
		report.Totals.FreshInputTokens = telemetryAddInt(report.Totals.FreshInputTokens, mainFresh+nativeFresh)
		report.Totals.ReasoningTokens = telemetryAddInt(report.Totals.ReasoningTokens, mainReasoning+nativeReasoning)
	}
	report.Totals.ObservedMs += observed
	if report.Totals.Model == "" {
		report.Totals.Model = mainModel
	}
	if billed != nil {
		report.Totals.BilledUSD = telemetryAddUSD(report.Totals.BilledUSD, *billed)
	}
	if estimated != nil {
		report.Totals.EstimatedUSD = telemetryAddUSD(report.Totals.EstimatedUSD, *estimated)
	}
	if priceVersion != "" {
		report.Totals.PriceVersion = priceVersion
	}
	if coverage != "unknown" {
		report.Totals.Coverage = coverage
	}
	if quality != "unknown" {
		report.Totals.Quality = quality
	}
	report.Sources = append(report.Sources,
		telemetrySource{Source: "main", Turns: mainTurns, Completed: completed, Running: running, InputTokens: telemetryIntPtr(mainInput, known > 0), CachedInputTokens: telemetryIntPtr(mainCached, known > 0), FreshInputTokens: telemetryIntPtr(mainFresh, known > 0), ReasoningTokens: telemetryIntPtr(mainReasoning, known > 0), OutputTokens: telemetryIntPtr(mainOutput, known > 0), TotalTokens: telemetryIntPtr(mainTotal, known > 0), ObservedMs: observed, Model: mainModel, Coverage: coverage, Quality: quality},
		telemetrySource{Source: "native", Turns: nativeTurns, InputTokens: telemetryIntPtr(nativeInput, nativeTurns > 0), CachedInputTokens: telemetryIntPtr(nativeCached, nativeTurns > 0), FreshInputTokens: telemetryIntPtr(nativeFresh, nativeTurns > 0), ReasoningTokens: telemetryIntPtr(nativeReasoning, nativeTurns > 0), OutputTokens: telemetryIntPtr(nativeOutput, nativeTurns > 0), TotalTokens: telemetryIntPtr(nativeTotal, nativeTurns > 0), Model: nativeModel, Coverage: coverage, Quality: quality},
		telemetrySource{Source: "offload", Attempts: attempts, Retries: retries, Failures: failures, Verified: verified, BilledUSD: billed, EstimatedUSD: estimated, Coverage: telemetryLedgerCoverage(attempts), Quality: quality},
		telemetrySource{Source: "hooks", Events: events},
	)
	for _, group := range groups {
		report.Groups = append(report.Groups, *group)
	}
}

// telemetryJoinOffload joins the local ledger of one bound turn.
func telemetryJoinOffload(sess *telemetrySession, turn *telemetryTurn) {
	if turn.Offload != nil || turn.TurnID == "" || sess.SessionID == "" {
		return
	}
	counters := telemetryCounters{}
	if turn.Input != nil && turn.Cached != nil && turn.Output != nil {
		counters = telemetryCounters{Input: *turn.Input, Cached: *turn.Cached, Output: *turn.Output, Known: true}
	}
	facts := telemetryOffloadFacts(sess.SessionID, turn.TurnID, counters, turn.Model)
	if facts == nil {
		return
	}
	turn.Offload = facts
	if facts.Quality != "unknown" {
		turn.Quality = facts.Quality
	}
}

// telemetryAddGroup adds one turn to its comparable group.
func telemetryAddGroup(groups map[string]*telemetryGroup, turn *telemetryTurn, project string) {
	key := turn.Kind + "|" + turn.Model + "|" + turn.Effort
	group := groups[key]
	if group == nil {
		group = &telemetryGroup{Model: turn.Model, Effort: turn.Effort, Kind: turn.Kind, Project: project, Quality: "unknown"}
		groups[key] = group
	}
	group.Turns++
	if turn.Quality == "verified" {
		group.Verified++
		group.QualityComplete = true
	} else if turn.Quality == "failed" {
		group.Failed++
		group.QualityComplete = true
	} else if turn.Quality == "" || turn.Quality == "unknown" {
		group.QualityComplete = false
	}
	if turn.Offload != nil {
		group.ScopeCount += turn.Offload.Attempts + turn.Offload.Failures
		if turn.Offload.CostComplete && turn.Offload.CostBasis != "" {
			group.CostComplete = true
			if group.CostBasis == "" {
				group.CostBasis = turn.Offload.CostBasis
			}
			if turn.Offload.PriceVersion != "" {
				group.PriceVersion = turn.Offload.PriceVersion
			}
		} else {
			group.CostComplete = false
		}
	} else {
		group.CostComplete = false
	}
	if turn.Total != nil {
		group.TotalTokens = telemetryAddInt(group.TotalTokens, *turn.Total)
	}
	if turn.Offload != nil {
		if turn.Offload.BilledUSD != nil {
			group.BilledUSD = telemetryAddUSD(group.BilledUSD, *turn.Offload.BilledUSD)
		}
		if turn.Offload.EstimatedUSD != nil {
			group.EstimatedUSD = telemetryAddUSD(group.EstimatedUSD, *turn.Offload.EstimatedUSD)
		}
	}
}

// telemetryIntPtr returns a pointer to a counter, or nothing when it is zero.
func telemetryIntPtr(value int64, known bool) *int64 {
	if !known {
		return nil
	}
	sum := value
	return &sum
}

// telemetryLedgerCoverage names the coverage of the joined ledger.
func telemetryLedgerCoverage(attempts int) string {
	if attempts == 0 {
		return "unknown"
	}
	return "partial"
}

// telemetryOrderSources keeps the source order stable.
func telemetryOrderSources(sources []telemetrySource) []telemetrySource {
	order := map[string]int{"main": 0, "native": 1, "offload": 2, "hooks": 3}
	sort.SliceStable(sources, func(i, j int) bool { return order[sources[i].Source] < order[sources[j].Source] })
	return sources
}

// telemetryOrderGroups keeps the group order stable.
func telemetryOrderGroups(groups []telemetryGroup) []telemetryGroup {
	sort.SliceStable(groups, func(i, j int) bool {
		if groups[i].Model != groups[j].Model {
			return groups[i].Model < groups[j].Model
		}
		return groups[i].Effort < groups[j].Effort
	})
	return groups
}

// telemetryAddInt adds one counter to a total.
func telemetryAddInt(current *int64, value int64) *int64 {
	if current == nil {
		sum := value
		return &sum
	}
	sum := *current + value
	return &sum
}

// telemetryAddUSD adds one amount to a total.
func telemetryAddUSD(current *float64, value float64) *float64 {
	if current == nil {
		sum := value
		return &sum
	}
	sum := *current + value
	return &sum
}

// OrchestrateLearn builds local learning candidates from the committed
// facts. A candidate is never activated.
func OrchestrateLearn(root string, raw []byte, env OrchestratorEnv) (any, error) {
	home, err := telemetryHome(env)
	if err != nil {
		return nil, err
	}
	filter, err := decodeTelemetryFilter(raw)
	if err != nil {
		return nil, err
	}
	groups, err := telemetryGroups(home, filter)
	if err != nil {
		return nil, err
	}
	report := telemetryReport{Action: "learn", Activated: false, Note: "candidates are inactive; nothing is applied"}
	for index, group := range groups {
		if group.Turns == 0 || group.Verified == 0 {
			// A candidate comes from a verified outcome only.
			continue
		}
		candidate := telemetryCandidateView{
			Index:        index,
			Model:        group.Model,
			Effort:       group.Effort,
			Turns:        group.Turns,
			Verified:     group.Verified,
			Failed:       group.Failed,
			TotalTokens:  group.TotalTokens,
			BilledUSD:    group.BilledUSD,
			EstimatedUSD: group.EstimatedUSD,
			Comparable:   len(groups) > 1,
		}
		report.Candidates = append(report.Candidates, candidate)
		telemetryStoreCandidate(home, candidate)
	}
	return report, nil
}

// telemetryGroups answers the committed groups of the private state.
func telemetryGroups(home string, filter telemetryFilter) ([]telemetryGroup, error) {
	projects, err := telemetryProjects(home)
	if err != nil {
		return nil, err
	}
	groups := []telemetryGroup{}
	for _, project := range projects {
		if filter.Project != "" && project != filter.Project {
			continue
		}
		state, err := loadTelemetryState(telemetryStateDir(home), telemetryProjectHash(project))
		if err != nil {
			continue
		}
		partial := telemetryReport{}
		telemetryMergeReport(&partial, state)
		groups = append(groups, partial.Groups...)
	}
	return telemetryOrderGroups(groups), nil
}

// telemetryStoreCandidate writes one inactive candidate into the private home.
func telemetryStoreCandidate(home string, candidate telemetryCandidateView) {
	dir := filepath.Join(home, "telemetry", "candidates")
	if err := ensureDirNoSymlinks(dir); err != nil {
		return
	}
	name := telemetryDigest(candidate.Model+"|"+candidate.Effort) + ".json"
	payload := map[string]any{
		"version":       telemetryStateVersion,
		"status":        "inactive",
		"source":        "lite-skill orchestrate learn",
		"model":         candidate.Model,
		"effort":        candidate.Effort,
		"turns":         candidate.Turns,
		"verified":      candidate.Verified,
		"failed":        candidate.Failed,
		"total_tokens":  candidate.TotalTokens,
		"billed_usd":    candidate.BilledUSD,
		"estimated_usd": candidate.EstimatedUSD,
		"note":          "inactive candidate; evaluation never activates it",
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return
	}
	_ = writeJSONAtomic(dir, name, json.RawMessage(data), true)
}

// OrchestrateEvaluate replays the comparable outcomes of the local facts.
// No candidate is ever activated.
func OrchestrateEvaluate(root string, raw []byte, env OrchestratorEnv) (any, error) {
	home, err := telemetryHome(env)
	if err != nil {
		return nil, err
	}
	filter, err := decodeTelemetryFilter(raw)
	if err != nil {
		return nil, err
	}
	groups, err := telemetryGroups(home, filter)
	if err != nil {
		return nil, err
	}
	report := telemetryReport{Action: "evaluate", Activated: false, Note: "replay of comparable committed outcomes; nothing is applied"}
	for index, group := range groups {
		if group.Turns == 0 {
			continue
		}
		comparable := 0
		for _, other := range groups {
			if other.Project != group.Project || other.Kind != group.Kind {
				continue
			}
			if other.Model == group.Model && other.Effort == group.Effort {
				continue
			}
			if other.Turns == 0 || (other.Verified == 0 && other.Failed == 0) {
				continue
			}
			if !telemetryLikeForLike(group, other) {
				continue
			}
			comparable++
		}
		evaluation := telemetryEvaluationView{
			Index:            index,
			Model:            group.Model,
			Effort:           group.Effort,
			ComparableGroups: comparable,
			Verified:         group.Verified,
			Failed:           group.Failed,
		}
		switch {
		case comparable == 0:
			evaluation.Verdict = "no_comparable_outcomes"
			evaluation.Note = "no other group of the same scope has committed outcomes"
		case group.Verified == 0 && group.Failed == 0:
			evaluation.Verdict = "no_evidence"
			evaluation.Note = "the group has no independent quality evidence"
		default:
			rate := float64(group.Verified) / float64(group.Turns)
			best := 0.0
			for _, other := range groups {
				if other.Project != group.Project || other.Kind != group.Kind {
					continue
				}
				if other.Model == group.Model && other.Effort == group.Effort {
					continue
				}
				if other.Turns == 0 || (other.Verified == 0 && other.Failed == 0) {
					continue
				}
				if !telemetryLikeForLike(group, other) {
					continue
				}
				otherRate := float64(other.Verified) / float64(other.Turns)
				if otherRate > best {
					best = otherRate
				}
			}
			perDollar := telemetryVerifiedPerDollar(group)
			bestPerDollar := 0.0
			for _, other := range groups {
				if other.Project != group.Project || other.Kind != group.Kind {
					continue
				}
				if other.Model == group.Model && other.Effort == group.Effort {
					continue
				}
				if !telemetryLikeForLike(group, other) {
					continue
				}
				if value := telemetryVerifiedPerDollar(other); value > bestPerDollar {
					bestPerDollar = value
				}
			}
			switch {
			case rate < best:
				evaluation.Verdict = "not_better_than_comparable"
				evaluation.Note = "the verified rate is below a comparable group"
			case rate > best && perDollar > 0 && perDollar > bestPerDollar:
				evaluation.Verdict = "better_than_comparable"
				evaluation.Note = "the verified rate is not lower and the verified cost per dollar improves"
			case rate > best:
				evaluation.Verdict = "inconclusive"
				evaluation.Note = "the verified rate is higher but the verified cost per dollar does not improve"
			default:
				evaluation.Verdict = "inconclusive"
				evaluation.Note = "the verified rate equals every comparable group"
			}
		}
		if group.BilledUSD != nil && *group.BilledUSD > 0 {
			perDollar := float64(group.Verified) / *group.BilledUSD
			evaluation.VerifiedPerDollar = &perDollar
		}
		if group.EstimatedUSD != nil && *group.EstimatedUSD > 0 {
			perDollar := float64(group.Verified) / *group.EstimatedUSD
			evaluation.EstimatedVerifiedPerDollar = &perDollar
		}
		report.Evaluations = append(report.Evaluations, evaluation)
	}
	return report, nil
}

// OrchestrateTelemetry runs one read-only telemetry action. The action never
// dispatches, never authorizes and never activates a candidate.
func OrchestrateTelemetry(action, root string, raw []byte, env OrchestratorEnv) (any, error) {
	switch action {
	case "reconcile":
		return OrchestrateReconcile(root, raw, env)
	case "report":
		return OrchestrateReport(root, raw, env)
	case "learn":
		return OrchestrateLearn(root, raw, env)
	case "evaluate":
		return OrchestrateEvaluate(root, raw, env)
	default:
		return nil, fmt.Errorf("unknown telemetry action %q; use observe, reconcile, report, learn or evaluate", action)
	}
}

// telemetryWriteEventRecord writes one local telemetry record of one event.
// The record carries allowlisted values only.
func telemetryWriteEventRecord(home string, sess *telemetrySession, event telemetryEvent) {
	record := learning.TelemetryRecord{
		Source:   "codex_rollout",
		Event:    event.Name,
		Status:   "recorded",
		Role:     "lead",
		Model:    "",
		Coverage: "partial",
	}
	for _, turn := range sess.Turns {
		if event.Turn != "" && turn.TurnID != event.Turn {
			continue
		}
		record.TurnOrdinal = turn.Ordinal
		record.Model = turn.Model
		record.Effort = turn.Effort
		record.InputTokens = turn.Input
		record.CachedInputTokens = turn.Cached
		record.OutputTokens = turn.Output
		record.ReasoningTokens = turn.Reasoning
		record.TotalTokens = turn.Total
		record.Reuse = turn.Reuse
		if turn.Offload != nil {
			record.Attempts = turn.Offload.Attempts
			record.Retries = turn.Offload.Retries
			record.Failures = turn.Offload.Failures
			record.Verified = turn.Offload.Verified
			record.BilledUSD = turn.Offload.BilledUSD
			record.EstimatedUSD = turn.Offload.EstimatedUSD
			record.PriceVersion = turn.Offload.PriceVersion
			record.Coverage = turn.Offload.Coverage
			record.Quality = turn.Offload.Quality
		}
		break
	}
	_ = learning.AppendTelemetryRecord(home, record)
}

// telemetryLikeForLike reports whether two groups carry a complete and
// comparable cost. An incomplete amount never compares.
// telemetryLikeForLike reports whether two groups carry the same complete
// cost basis over the same execution scopes. An actual charge only compares
// with an actual charge, and an estimate only with an estimate of the same
// price list. An incomplete total or an unknown quality never compares.
func telemetryLikeForLike(left, right telemetryGroup) bool {
	if !left.CostComplete || !right.CostComplete {
		return false
	}
	if left.CostBasis == "" || left.CostBasis != right.CostBasis {
		return false
	}
	if left.CostBasis == "estimated" {
		if left.PriceVersion == "" || left.PriceVersion != right.PriceVersion {
			return false
		}
	}
	if !left.QualityComplete || !right.QualityComplete {
		return false
	}
	if left.ScopeCount == 0 || right.ScopeCount == 0 {
		return false
	}
	return true
}

// telemetryVerifiedPerDollar answers the verified count per dollar of the
// billed amount of one group.
func telemetryVerifiedPerDollar(group telemetryGroup) float64 {
	if group.BilledUSD == nil || *group.BilledUSD <= 0 {
		return 0
	}
	return float64(group.Verified) / *group.BilledUSD
}
