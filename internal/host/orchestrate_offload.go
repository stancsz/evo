package host

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	_ "modernc.org/sqlite"
)

const telemetryOffloadMaxRows = 256

// telemetryRate is one local price of one model.
type telemetryRate struct {
	Uncached  *float64
	CacheRead *float64
	Output    *float64
}

// telemetryPrices is the local price list of the host tools.
type telemetryPrices struct {
	Version string
	Source  string
	Models  map[string]telemetryRate
}

var (
	telemetryPriceVersionPattern = regexp.MustCompile(`PRICE_TABLE_VERSION\s*=\s*"([^"]{1,120})"`)
	telemetryPriceSourcePattern  = regexp.MustCompile(`PRICE_SOURCE\s*=\s*"([^"]{1,200})"`)
	telemetryPriceModelPattern   = regexp.MustCompile(`"([^"\n]{1,80})"\s*:\s*\{([^}]*)\}`)
	telemetryPriceRatePattern    = regexp.MustCompile(`"(uncached|cache_read|output|cache_write)"\s*:\s*([0-9]+(?:\.[0-9]+)?|None)`)
)

// telemetryOffloadKey is the key that the local Offload ledger uses for one
// turn of one thread. The ledger hashes the host digest once more.
func telemetryOffloadKey(threadID, turnID string) string {
	host := telemetryHostDigest("codex", threadID, turnID)
	sum := sha256.Sum256([]byte(host))
	return hex.EncodeToString(sum[:])[:16]
}

// telemetryHostDigest is the digest shape of the host task identifiers.
func telemetryHostDigest(parts ...string) string {
	var builder strings.Builder
	for _, part := range parts {
		builder.WriteString(part)
		builder.WriteString("\x1f")
	}
	sum := sha256.Sum256([]byte(builder.String()))
	return hex.EncodeToString(sum[:])[:16]
}

// telemetryOffloadDB is the local path of the Offload ledger.
func telemetryOffloadDB() string {
	base := strings.TrimSpace(os.Getenv("CODEX_HOME"))
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		base = filepath.Join(home, ".codex")
	}
	return filepath.Join(base, "skill-memories", "offload", "telemetry.sqlite3")
}

// telemetryOffloadFacts joins one bound turn with the local Offload ledger.
// The store is read only. A distinct attempt is counted once, a failure is
// counted once, and the lead is never added a second time as a usage.
// telemetryOffloadFacts joins one bound turn with the local Offload ledger.
// The store is read only. A distinct attempt is counted once, a failure is
// counted once, a resumed attempt is not a retry, and the lead is never added
// a second time as a usage.
func telemetryOffloadFacts(threadID, turnID string, delta telemetryCounters, model string) *telemetryOffload {
	facts := &telemetryOffload{Coverage: "unknown", Quality: "unknown"}
	if strings.TrimSpace(threadID) == "" || strings.TrimSpace(turnID) == "" {
		return nil
	}
	path := telemetryOffloadDB()
	if path == "" {
		return nil
	}
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return nil
	}
	handle, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro")
	if err != nil {
		return nil
	}
	defer handle.Close()
	key := telemetryOffloadKey(threadID, turnID)
	matched := false
	var leadStatus string
	lead := handle.QueryRow("SELECT usage_status FROM offload_leads WHERE turn_id = ?", key)
	if err := lead.Scan(&leadStatus); err == nil {
		matched = true
		facts.Lead = true
	}
	telemetryJoinCost(handle, facts, key, true)
	rows, err := handle.Query("SELECT attempt_key, role, mode, exit_code, exit_status, usage_status, input_tokens, cached_input_tokens, output_tokens FROM offload_attempts WHERE turn_id = ? LIMIT ?", key, telemetryOffloadMaxRows)
	if err == nil {
		defer rows.Close()
		seen := map[string]bool{}
		for rows.Next() {
			var attemptKey, role, mode, exitStatus, usageStatus string
			var exitCode int64
			var input, cached, output sql.NullInt64
			if err := rows.Scan(&attemptKey, &role, &mode, &exitCode, &exitStatus, &usageStatus, &input, &cached, &output); err != nil {
				continue
			}
			if seen[attemptKey] {
				// The same attempt is never counted twice.
				facts.Retries++
				continue
			}
			seen[attemptKey] = true
			matched = true
			if role == "lead" {
				continue
			}
			facts.Attempts++
			if mode == "resume" {
				// A resumed session is not a retry of the same attempt.
				facts.Resumed++
			}
			if exitCode != 0 || (exitStatus != "" && exitStatus != "ok") {
				facts.Failures++
			}
			if usageStatus == "complete" {
				if input.Valid {
					facts.InputTokens = telemetryAddInt(facts.InputTokens, input.Int64)
				}
				if cached.Valid {
					facts.CachedInputTokens = telemetryAddInt(facts.CachedInputTokens, cached.Int64)
				}
				if output.Valid {
					facts.OutputTokens = telemetryAddInt(facts.OutputTokens, output.Int64)
				}
			}
			telemetryJoinCost(handle, facts, attemptKey, false)
		}
	}
	// The task is verified only by one unique accepted lead verdict or by a
	// trustworthy independent check. A worker row alone never verifies it.
	var leadVerdict, leadLabel sql.NullString
	leadOutcome := handle.QueryRow("SELECT verdict, label FROM offload_outcomes WHERE turn_id = ? AND role = 'lead'", key)
	if err := leadOutcome.Scan(&leadVerdict, &leadLabel); err == nil {
		matched = true
		if leadVerdict.Valid {
			facts.Verdict = leadVerdict.String
		}
		if leadLabel.Valid {
			facts.Label = leadLabel.String
		}
	}
	if !matched {
		return nil
	}
	facts.Matched = true
	switch facts.Verdict {
	case "accepted":
		facts.Verified = 1
		facts.Quality = "verified"
	case "failed":
		facts.Quality = "failed"
	default:
		facts.Quality = "unknown"
	}
	if facts.Failures > 0 && facts.Quality == "unknown" {
		facts.Quality = "failed"
	}
	if facts.Coverage == "unknown" {
		facts.Coverage = "partial"
	}
	if prices, ok := telemetryLoadPrices(); ok {
		if estimate, ok := telemetryEstimateUSD(prices, model, delta); ok {
			facts.EstimatedUSD = &estimate
			facts.PriceVersion = prices.Version
		}
	}
	// The cost is complete only when every scope of the turn carries one.
	facts.CostComplete = facts.CostRows > 0 && facts.CostRows == facts.CostCompleteRows
	switch {
	case facts.BilledUSD != nil:
		facts.CostBasis = "actual"
	case facts.EstimatedUSD != nil:
		facts.CostBasis = "estimated"
	}
	return facts
}

// telemetryJoinCost adds the charge of one scope. An incomplete amount stays
// unknown and is never treated as a complete cost.
func telemetryJoinCost(handle *sql.DB, facts *telemetryOffload, scopeKey string, lead bool) {
	var listUSD, listKnownUSD, actualUSD sql.NullFloat64
	var listComplete int
	var actualSource sql.NullString
	row := handle.QueryRow("SELECT list_usd, list_known_usd, list_complete, actual_usd, actual_source FROM offload_costs WHERE scope_key = ?", scopeKey)
	if err := row.Scan(&listUSD, &listKnownUSD, &listComplete, &actualUSD, &actualSource); err != nil {
		return
	}
	if actualUSD.Valid && actualSource.Valid && actualSource.String != "" {
		facts.BilledUSD = telemetryAddUSD(facts.BilledUSD, actualUSD.Float64)
	}
	facts.CostRows++
	if listComplete == 1 && listUSD.Valid {
		facts.Coverage = "complete"
		facts.CostCompleteRows++
		return
	}
	if lead {
		// The known subtotal of an incomplete list is never a whole cost.
		facts.Coverage = "partial"
	}
}

// telemetryJoinAttemptCost adds the charge of one worker attempt.
func telemetryJoinAttemptCost(handle *sql.DB, facts *telemetryOffload, attemptKey string) {
	var listUSD, listKnownUSD, actualUSD sql.NullFloat64
	var listComplete int
	var actualSource sql.NullString
	row := handle.QueryRow("SELECT list_usd, list_known_usd, list_complete, actual_usd, actual_source FROM offload_costs WHERE scope_key = ?", attemptKey)
	if err := row.Scan(&listUSD, &listKnownUSD, &listComplete, &actualUSD, &actualSource); err != nil {
		return
	}
	if actualUSD.Valid && actualSource.Valid && actualSource.String != "" {
		facts.BilledUSD = telemetryAddUSD(facts.BilledUSD, actualUSD.Float64)
	}
	if listComplete == 1 && listUSD.Valid {
		facts.Coverage = "complete"
	} else if listKnownUSD.Valid {
		facts.Coverage = "partial"
	}
}

// telemetryLoadPrices reads the local price list of the host tools. A price
// that cannot be read is never invented.
func telemetryLoadPrices() (telemetryPrices, bool) {
	base := strings.TrimSpace(os.Getenv("CODEX_HOME"))
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return telemetryPrices{}, false
		}
		base = filepath.Join(home, ".codex")
	}
	path := filepath.Join(base, "skills", "offload", "scripts", "usage_cost.py")
	data, err := os.ReadFile(path)
	if err != nil {
		return telemetryPrices{}, false
	}
	if len(data) > 1<<20 {
		data = data[:1<<20]
	}
	text := string(data)
	version := telemetryPriceVersionPattern.FindStringSubmatch(text)
	source := telemetryPriceSourcePattern.FindStringSubmatch(text)
	if version == nil || source == nil {
		return telemetryPrices{}, false
	}
	prices := telemetryPrices{Version: version[1], Source: source[1], Models: map[string]telemetryRate{}}
	for _, match := range telemetryPriceModelPattern.FindAllStringSubmatch(text, -1) {
		model := strings.TrimSpace(match[1])
		if model == "" || !strings.Contains(model, "/") {
			continue
		}
		rate := telemetryRate{}
		for _, field := range telemetryPriceRatePattern.FindAllStringSubmatch(match[2], -1) {
			if field[2] == "None" {
				continue
			}
			value, err := strconv.ParseFloat(field[2], 64)
			if err != nil {
				continue
			}
			switch field[1] {
			case "uncached":
				rate.Uncached = &value
			case "cache_read":
				rate.CacheRead = &value
			case "output":
				rate.Output = &value
			}
		}
		if rate.Uncached == nil || rate.CacheRead == nil || rate.Output == nil {
			continue
		}
		prices.Models[model] = rate
	}
	if len(prices.Models) == 0 {
		return telemetryPrices{}, false
	}
	return prices, true
}

// telemetryEstimateUSD prices one delta with the local price list. A model
// outside the list has no estimate.
func telemetryEstimateUSD(prices telemetryPrices, model string, tokens telemetryCounters) (float64, bool) {
	rate, ok := prices.Models[strings.TrimSpace(model)]
	if !ok || !tokens.Known {
		return 0, false
	}
	uncached := tokens.Input - tokens.Cached
	if uncached < 0 {
		return 0, false
	}
	total := (float64(uncached)*(*rate.Uncached) + float64(tokens.Cached)*(*rate.CacheRead) + float64(tokens.Output)*(*rate.Output)) / 1000000.0
	return total, true
}
