package host

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	telemetryRolloutMaxBytes = 32 << 20
	telemetryRolloutMaxScan  = 4000
)

var telemetryIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8,32}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// rolloutScan is the result of one bounded read of a transcript.
type rolloutScan struct {
	Found       bool
	Path        string
	Offset      int64
	SessionID   string
	ParentID    string
	Model       string
	Effort      string
	Baseline    telemetryCounters
	Cumulative  telemetryCounters
	BaselineOK  bool
	Complete    bool
	EndUnix     int64
	StartUnix   int64
	TurnID      string
	TurnSeen    bool
	PriorStarts int
	PriorKnown  bool
}

// telemetryTrustedTranscript resolves the transcript of one session. A path
// that the host supplies is trusted only under the transcript root and only
// when its name carries the same session.
func telemetryTrustedTranscript(session, supplied string) (string, bool) {
	if !telemetryIDPattern.MatchString(session) {
		return "", false
	}
	root := telemetryCodexRoot()
	if root == "" {
		return "", false
	}
	suffix := "-" + session + ".jsonl"
	candidates := []string{}
	if strings.TrimSpace(supplied) != "" {
		candidates = append(candidates, supplied)
	}
	for _, day := range telemetrySessionDays(session) {
		folder := filepath.Join(root, day)
		entries, err := os.ReadDir(folder)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || !strings.HasPrefix(name, "rollout-") || !strings.HasSuffix(name, suffix) {
				continue
			}
			return filepath.Join(folder, name), true
		}
	}
	found := ""
	visited := 0
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		visited++
		if visited > telemetryRolloutMaxScan {
			return filepath.SkipAll
		}
		if entry.IsDir() {
			return nil
		}
		name := entry.Name()
		if !strings.HasPrefix(name, "rollout-") || !strings.HasSuffix(name, suffix) {
			return nil
		}
		found = path
		return filepath.SkipAll
	})
	if found != "" {
		candidates = append(candidates, found)
	}
	for _, candidate := range candidates {
		if telemetryTrustedTranscriptPath(root, candidate, suffix) {
			return filepath.Clean(candidate), true
		}
	}
	return "", false
}

// telemetryTrustedTranscriptPath checks one candidate path.
func telemetryTrustedTranscriptPath(root, candidate, suffix string) bool {
	if !filepath.IsAbs(candidate) {
		return false
	}
	clean := filepath.Clean(candidate)
	absoluteRoot, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	if !strings.HasPrefix(strings.ToLower(clean), strings.ToLower(absoluteRoot)) {
		return false
	}
	name := filepath.Base(clean)
	if !strings.HasPrefix(name, "rollout-") || !strings.HasSuffix(name, suffix) {
		return false
	}
	info, err := os.Stat(clean)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	return true
}

// telemetrySessionDays answers the day folders of one session.
func telemetrySessionDays(session string) []string {
	text := strings.ReplaceAll(session, "-", "")
	if len(text) < 12 {
		return nil
	}
	millis, err := strconv.ParseInt(text[:12], 16, 64)
	if err != nil || millis <= 0 {
		return nil
	}
	stamp := time.UnixMilli(millis).UTC()
	days := []string{}
	for offset := -1; offset <= 1; offset++ {
		day := stamp.AddDate(0, 0, offset)
		days = append(days, day.Format("2006")+"/"+day.Format("01")+"/"+day.Format("02"))
	}
	return days
}

// telemetryCodexRoot is the local transcript root of the host.
func telemetryCodexRoot() string {
	base := strings.TrimSpace(os.Getenv("CODEX_HOME"))
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		base = filepath.Join(home, ".codex")
	}
	return filepath.Join(base, "sessions")
}

// telemetryScanTurn reads the transcript of one session up to the end of one
// bound turn. The reading stops at that turn, so a later turn is never read
// and never counted.
func telemetryScanTurn(path, turnID string, from int64, baseline telemetryCounters, baselineOK bool, cumulative telemetryCounters) (rolloutScan, error) {
	scan := rolloutScan{Path: path, Baseline: baseline, BaselineOK: baselineOK, Cumulative: cumulative}
	handle, err := os.Open(path)
	if err != nil {
		return scan, err
	}
	defer handle.Close()
	if _, err := handle.Seek(from, io.SeekStart); err != nil {
		return scan, err
	}
	reader := bufio.NewReaderSize(handle, 1<<20)
	offset := from
	counters := cumulative
	budget := int64(telemetryRolloutMaxBytes)
	bound := strings.TrimSpace(turnID)
	seen := bound != ""
	prior := 0
	priorKnown := true
	for budget > 0 {
		line, err := reader.ReadString('\n')
		if err != nil {
			// A partial line is never consumed: the next call reads it.
			break
		}
		budget -= int64(len(line))
		offset += int64(len(line))
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		var record map[string]any
		if err := json.Unmarshal([]byte(trimmed), &record); err != nil {
			continue
		}
		kind, _ := orchestratorEventField(record, "type")
		payload := orchestratorNestedPayloadMap(record)
		if payload == nil {
			continue
		}
		switch kind {
		case "session_meta":
			if session, ok := orchestratorEventField(payload, "session_id", "id"); ok {
				scan.SessionID = session
			}
			if parent, ok := orchestratorEventField(payload, "parent_thread_id", "parent_threadId", "parent_session_id"); ok {
				scan.ParentID = parent
			}
			if model, ok := orchestratorEventField(payload, "model"); ok {
				scan.Model = model
			}
		case "turn_context":
			if model, ok := orchestratorEventField(payload, "model"); ok {
				scan.Model = model
			}
			if effort, ok := orchestratorEventField(payload, "effort", "reasoning_effort", "reasoningEffort"); ok {
				scan.Effort = effort
			} else if collaboration, ok := payload["collaboration_mode"].(map[string]any); ok {
				if settings, ok := collaboration["settings"].(map[string]any); ok {
					if effort, ok := orchestratorEventField(settings, "reasoning_effort", "effort"); ok {
						scan.Effort = effort
					}
				}
			}
		case "event_msg":
			event, _ := orchestratorEventField(payload, "type")
			switch event {
			case "task_started":
				identifier, _ := orchestratorEventField(payload, "turn_id", "turnId")
				if !seen {
					// A task that started before the bound turn is the history.
					prior++
				}
				if bound == "" {
					// The first turn of a child transcript is its own turn.
					bound = identifier
					seen = true
					scan.TurnID = identifier
					if !scan.BaselineOK {
						scan.Baseline = counters
						if !scan.Baseline.Known {
							scan.Baseline = telemetryCounters{Known: true}
						}
						scan.BaselineOK = true
					}
					continue
				}
				if identifier == bound {
					seen = true
					scan.TurnSeen = true
					scan.TurnID = identifier
					scan.PriorStarts = prior
					scan.PriorKnown = true
					if started, ok := orchestratorNumericField(payload, "started_at"); ok {
						scan.StartUnix = started
					}
					if !scan.BaselineOK {
						scan.Baseline = counters
						if !scan.Baseline.Known {
							scan.Baseline = telemetryCounters{Known: true}
						}
						scan.BaselineOK = true
					}
				}
			case "task_complete":
				identifier, _ := orchestratorEventField(payload, "turn_id", "turnId")
				if (identifier != "" && identifier == bound) || (identifier == "" && seen) {
					scan.Complete = true
					if stamp, ok := orchestratorNumericField(payload, "completed_at"); ok {
						scan.EndUnix = stamp
					}
					scan.Offset = offset
					scan.Cumulative = counters
					scan.Found = true
					return scan, nil
				}
			case "token_count":
				if info, ok := payload["info"].(map[string]any); ok {
					if totals, ok := info["total_token_usage"].(map[string]any); ok {
						counters = telemetryCountersOf(totals)
					}
				}
			}
		case "token_usage_record":
			if totals, ok := payload["thread_token_usage"].(map[string]any); ok {
				counters = telemetryCountersOf(totals)
			} else if totals, ok := payload["turn_token_usage"].(map[string]any); ok {
				counters = telemetryCountersOf(totals)
			} else if totals, ok := payload["usage"].(map[string]any); ok {
				counters = telemetryCountersOf(totals)
			}
		}
	}
	scan.Offset = offset
	scan.Cumulative = counters
	scan.PriorStarts = prior
	scan.PriorKnown = priorKnown && seen
	scan.Found = true
	return scan, nil
}

// orchestratorNestedPayloadMap returns the payload object of one record.
func orchestratorNestedPayloadMap(record map[string]any) map[string]any {
	payload, ok := record["payload"].(map[string]any)
	if !ok || payload == nil {
		return nil
	}
	return payload
}

// telemetryCountersOf reads one counter reading.
func telemetryCountersOf(payload map[string]any) telemetryCounters {
	counters := telemetryCounters{}
	found := false
	for _, entry := range []struct {
		key    string
		target *int64
	}{
		{"input_tokens", &counters.Input},
		{"cached_input_tokens", &counters.Cached},
		{"output_tokens", &counters.Output},
		{"reasoning_output_tokens", &counters.Reasoning},
		{"cache_write_input_tokens", &counters.CacheWrite},
	} {
		if value, ok := orchestratorNumericField(payload, entry.key); ok {
			*entry.target = value
			found = true
		}
	}
	counters.Known = found
	return counters
}

// telemetryApplyDelta computes the delta of one turn from its counters.
// telemetryApplyDelta computes the delta of one turn from its counters. The
// reuse of the turn is the reuse of the session: a prior distinct task of the
// same session. An unknown history leaves it unknown.
func telemetryApplyDelta(turn *telemetryTurn) {
	if !turn.Cumulative.Known || !turn.BaselineOK || !turn.Baseline.Known {
		return
	}
	input := turn.Cumulative.Input - turn.Baseline.Input
	cached := turn.Cumulative.Cached - turn.Baseline.Cached
	output := turn.Cumulative.Output - turn.Baseline.Output
	reasoning := turn.Cumulative.Reasoning - turn.Baseline.Reasoning
	if input < 0 || cached < 0 || output < 0 || reasoning < 0 {
		return
	}
	turn.Input = &input
	turn.Cached = &cached
	turn.Output = &output
	turn.Reasoning = &reasoning
	fresh := input - cached
	turn.Fresh = &fresh
	total := input + output
	turn.Total = &total
	if turn.PriorKnown {
		reuse := turn.PriorStarts > 0
		turn.Reuse = &reuse
	}
}

// telemetryChildTurn answers the turn of a child transcript. A reused child
// names the root turn of its task; otherwise the turn that starts inside the
// boundary of the parent turn is the turn of the child.
func telemetryChildTurn(path, parentTurn string, parentStart int64) (string, bool) {
	handle, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer handle.Close()
	reader := bufio.NewReaderSize(handle, 1<<20)
	first := ""
	firstStart := int64(0)
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			break
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		var record map[string]any
		if err := json.Unmarshal([]byte(trimmed), &record); err != nil {
			continue
		}
		if kind, _ := orchestratorEventField(record, "type"); kind != "event_msg" {
			continue
		}
		payload := orchestratorNestedPayloadMap(record)
		if payload == nil {
			continue
		}
		if event, _ := orchestratorEventField(payload, "type"); event != "task_started" {
			continue
		}
		identifier, _ := orchestratorEventField(payload, "turn_id", "turnId")
		root, _ := orchestratorEventField(payload, "root_turn_id", "rootTurnId")
		if root != "" && parentTurn != "" && root == parentTurn {
			return identifier, identifier != ""
		}
		if first == "" {
			first = identifier
			if started, ok := orchestratorNumericField(payload, "started_at"); ok {
				firstStart = started
			}
		}
	}
	if first == "" {
		return "", false
	}
	if parentStart > 0 && firstStart > 0 && firstStart < parentStart {
		return "", false
	}
	return first, true
}

// telemetryTranscriptSessionID answers the session of a transcript name.
func telemetryTranscriptSessionID(name string) string {
	if !strings.HasPrefix(name, "rollout-") || !strings.HasSuffix(name, ".jsonl") {
		return ""
	}
	identifier := strings.TrimSuffix(name, ".jsonl")
	if len(identifier) < 36 {
		return ""
	}
	identifier = identifier[len(identifier)-36:]
	if !telemetryIDPattern.MatchString(identifier) {
		return ""
	}
	return identifier
}
