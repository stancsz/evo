package episodes

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestMetadataOrigin(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LITE_SKILL_HOME", t.TempDir())
	t.Setenv("OTEL_SDK_DISABLED", "")
	t.Setenv("CODEX_ORCHESTRATOR_TELEMETRY", "")
	t.Chdir(dir)
	var out bytes.Buffer
	if err := Run([]string{"collect", "enable"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	for _, origin := range []string{"codex-metadata", ""} {
		for _, kind := range []string{"SessionStart", "UserPromptSubmit", "Stop"} {
			b, _ := json.Marshal(map[string]any{"session_id": "session", "turn_id": "turn", "cwd": dir, "source": "startup", "origin": origin, "hook_event_name": kind, "duration_ms": 52})
			if err := Run([]string{"collect", "observe"}, bytes.NewReader(b), &out); err != nil {
				t.Fatal(err)
			}
		}
	}
	h, _ := home()
	p, _ := root(dir)
	db, e := open(h, p)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var count, ms int
	if db.QueryRow("select count(*) from events").Scan(&count) != nil || count != 3 {
		t.Fatal(count)
	}
	if db.QueryRow("select duration_ms from live_turns where status='completed'").Scan(&ms) != nil || ms != 52 {
		t.Fatal(ms)
	}
	if err := Run([]string{"collect", "purge", "--confirm"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	if db.QueryRow("select count(*) from live_turns").Scan(&count) != nil || count != 0 {
		t.Fatal(count)
	}
	if _, e = os.Stat(filepath.Join(h, p, "private.sqlite")); e != nil {
		t.Fatal(e)
	}
}
