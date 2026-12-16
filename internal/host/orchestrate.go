package host

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/stancsz/lite-skill/internal/learning"
)

// Orchestrator kernel for the optional codex-orchestrator skill.
//
// The kernel is local and advisory. It never launches a shell, never
// dispatches work and never grants permission. It keeps a minimal, private
// task state, answers routing questions from a hash-locked policy file and
// answers Codex hook events with small, safe receipts.

const (
	orchestratorPolicyFile     = "policy.json"
	orchestratorProposalWorker = "sol-fixer"
	orchestratorTaskVersion    = 1
	orchestratorMaxScopeFiles  = 64
	orchestratorMaxReceipts    = 24
	orchestratorMaxFailures    = 3
	orchestratorLockAttempts   = 40
	orchestratorLockDelay      = 25 * time.Millisecond
	orchestratorStaleLock      = 60 * time.Second
	orchestratorTextLimit      = 200
)

const orchestratorNote = "Model labels are routing recommendations only; this runtime performs no dispatch and grants no permission."

// PolicyAssignment is one model and reasoning effort pair.
type PolicyAssignment struct {
	Model  string `json:"model"`
	Effort string `json:"effort"`
}

// Policy is the hash-locked routing policy of the skill folder.
type Policy struct {
	Version    int                         `json:"version"`
	MaxWorkers int                         `json:"max_workers"`
	Leads      map[string]PolicyAssignment `json:"leads"`
	Workers    map[string]PolicyAssignment `json:"workers"`
	// Digest identifies the validated policy file without exposing it.
	Digest string `json:"-"`
}

// Frozen v1 routing table. A policy file that drifts from this table is
// rejected instead of silently changing the routing contract.
var frozenPolicyLeads = map[string]PolicyAssignment{
	"routine":  {Model: "gpt-6.1-terra", Effort: "low"},
	"complex":  {Model: "gpt-6.2-sol", Effort: "low"},
	"planning": {Model: "gpt-6.2-sol", Effort: "medium"},
	"creative": {Model: "gpt-6.2-sol", Effort: "high"},
	"frontier": {Model: "gpt-6.3-astra", Effort: "high"},
}

var frozenPolicyWorkers = map[string]PolicyAssignment{
	"luna-worker":      {Model: "gpt-6-luna", Effort: "low"},
	"terra-specialist": {Model: "gpt-6.1-terra", Effort: "low"},
	"sol-fixer":        {Model: "gpt-6.2-sol", Effort: "medium"},
	"astra-breaker":    {Model: "gpt-6.3-astra", Effort: "high"},
}

var knownOrchestratorModels = map[string]bool{
	"gpt-6-luna":    true,
	"gpt-6.1-terra": true,
	"gpt-6.2-sol":   true,
	"gpt-6.3-astra": true,
}

var knownOrchestratorEfforts = map[string]bool{"low": true, "medium": true, "high": true}

// OrchestratorCapabilities states what this runtime can and cannot do.
type OrchestratorCapabilities struct {
	Dispatch                      bool `json:"dispatch"`
	Permission                    bool `json:"permission"`
	Execution                     bool `json:"execution"`
	ModelLabelsAreRecommendations bool `json:"model_labels_are_recommendations"`
}

// OrchestratorEnv carries the explicit host inputs of one call.
type OrchestratorEnv struct {
	Home    string
	Task    string
	Project string
}

// OrchestratorInput is the single JSON object accepted on stdin.
type OrchestratorInput struct {
	Task       string               `json:"task"`
	Owner      string               `json:"owner"`
	Revision   string               `json:"revision"`
	Action     string               `json:"action"`
	Project    string               `json:"project"`
	Scope      []string             `json:"scope"`
	Kind       string               `json:"kind"`
	Next       string               `json:"next"`
	Goal       string               `json:"goal"`
	Authorized bool                 `json:"authorized"`
	Worker     string               `json:"worker"`
	Receipt    string               `json:"receipt"`
	Cause      string               `json:"cause"`
	Evidence   string               `json:"evidence"`
	Verified   bool                 `json:"verified"`
	Changed    []string             `json:"changed"`
	Adapter    string               `json:"adapter"`
	Usage      *OrchestratorUsage   `json:"usage"`
	Metrics    *OrchestratorMetrics `json:"metrics"`
	// Token counts are optional host ledger values. They are projections only.
	ProjectTokens  *int64 `json:"project_tokens"`
	AstraTokens    *int64 `json:"astra_tokens"`
	ExpectedTokens *int64 `json:"expected_tokens"`
}

// OrchestratorRouteResult answers one routing question.
type OrchestratorRouteResult struct {
	Action       string                       `json:"action"`
	Kind         string                       `json:"kind"`
	Lead         PolicyAssignment             `json:"lead"`
	Worker       *OrchestratorRouteWorker     `json:"worker,omitempty"`
	MaxWorkers   int                          `json:"max_workers"`
	Adapter      *OrchestratorRouteAdapter    `json:"adapter,omitempty"`
	Projection   *OrchestratorRouteProjection `json:"projection,omitempty"`
	Capabilities OrchestratorCapabilities     `json:"capabilities"`
	Note         string                       `json:"note"`
}

// OrchestratorMetrics is an optional host receipt of one finished route.
// An unknown value stays absent instead of becoming a zero.
type OrchestratorMetrics struct {
	ActualModel       string   `json:"actual_model"`
	ActualEffort      string   `json:"actual_effort"`
	SessionReused     *bool    `json:"session_reused"`
	InputTokens       *int64   `json:"input_tokens"`
	CachedInputTokens *int64   `json:"cached_input_tokens"`
	OutputTokens      *int64   `json:"output_tokens"`
	BilledUSD         *float64 `json:"billed_usd"`
	EstimatedUSD      *float64 `json:"estimated_usd"`
}

// orchestratorValidateMetrics rejects impossible counters and unknown labels.
func orchestratorValidateMetrics(metrics *OrchestratorMetrics) error {
	if metrics == nil {
		return nil
	}
	if metrics.ActualModel != "" && !knownOrchestratorModels[metrics.ActualModel] {
		return fmt.Errorf("metrics.actual_model %q is not a known model", metrics.ActualModel)
	}
	if metrics.ActualEffort != "" && !knownOrchestratorEfforts[metrics.ActualEffort] {
		return fmt.Errorf("metrics.actual_effort %q is not a known effort", metrics.ActualEffort)
	}
	for _, entry := range []struct {
		name  string
		count *int64
	}{
		{"input_tokens", metrics.InputTokens},
		{"cached_input_tokens", metrics.CachedInputTokens},
		{"output_tokens", metrics.OutputTokens},
	} {
		if entry.count != nil && *entry.count < 0 {
			return fmt.Errorf("metrics.%s must be a nonnegative integer", entry.name)
		}
	}
	for _, entry := range []struct {
		name   string
		amount *float64
	}{
		{"billed_usd", metrics.BilledUSD},
		{"estimated_usd", metrics.EstimatedUSD},
	} {
		if entry.amount == nil {
			continue
		}
		if *entry.amount < 0 || math.IsNaN(*entry.amount) || math.IsInf(*entry.amount, 0) {
			return fmt.Errorf("metrics.%s must be a nonnegative amount", entry.name)
		}
	}
	return nil
}

// OrchestratorUsage is an optional host receipt of token usage.
type OrchestratorUsage struct {
	TotalTokens int64 `json:"total_tokens"`
	AstraTokens int64 `json:"astra_tokens"`
}

// OrchestratorProjectUsage is the accumulated project total under the
// private home.
type OrchestratorProjectUsage struct {
	Version     int                      `json:"version"`
	TotalTokens int64                    `json:"total_tokens"`
	AstraTokens int64                    `json:"astra_tokens"`
	Applied     []OrchestratorUsageEntry `json:"applied,omitempty"`
}

// OrchestratorUsageEntry records one applied usage receipt so a repeat is
// never counted twice.
type OrchestratorUsageEntry struct {
	Key    string `json:"key"`
	Task   string `json:"task"`
	Tokens int64  `json:"tokens"`
	Astra  int64  `json:"astra"`
}

// OrchestratorRouteAdapter names the requested adapter and the logical tier
// it addresses. The kernel never dispatches through it.
type OrchestratorRouteAdapter struct {
	Name        string `json:"name"`
	LogicalTier string `json:"logical_tier"`
	Dispatch    string `json:"dispatch"`
}

// OrchestratorRouteProjection is a host supplied token projection. It warns
// about the astra share and never enforces a quota.
type OrchestratorRouteProjection struct {
	ProjectTokens     *int64  `json:"project_tokens,omitempty"`
	AstraTokens       *int64  `json:"astra_tokens,omitempty"`
	ExpectedTokens    int64   `json:"expected_tokens,omitempty"`
	TotalTokens       *int64  `json:"total_tokens,omitempty"`
	CountsComplete    bool    `json:"counts_complete"`
	AstraSharePercent float64 `json:"astra_share_percent"`
	Warning           string  `json:"warning,omitempty"`
	QuotaEnforced     bool    `json:"quota_enforced"`
}

// OrchestratorRouteWorker is the worker half of a routing answer.
type OrchestratorRouteWorker struct {
	Name   string `json:"name"`
	Model  string `json:"model"`
	Effort string `json:"effort"`
}

// OrchestratorLifecycleResult answers one lifecycle call.
type OrchestratorLifecycleResult struct {
	Action               string                    `json:"action"`
	Task                 string                    `json:"task"`
	Status               string                    `json:"status"`
	Revision             string                    `json:"revision,omitempty"`
	Kind                 string                    `json:"kind,omitempty"`
	Scope                []string                  `json:"scope,omitempty"`
	ConsecutiveFailures  int                       `json:"consecutive_failures"`
	TotalFailures        int                       `json:"total_failures"`
	RequiresReassessment bool                      `json:"requires_reassessment"`
	Ambiguous            bool                      `json:"ambiguous,omitempty"`
	Escalation           string                    `json:"escalation"`
	Dispatch             string                    `json:"dispatch"`
	Verified             bool                      `json:"verified"`
	Receipt              string                    `json:"receipt,omitempty"`
	Evidence             string                    `json:"evidence,omitempty"`
	Changed              []string                  `json:"changed,omitempty"`
	LearningCandidate    string                    `json:"learning_candidate,omitempty"`
	ProjectUsage         *OrchestratorProjectUsage `json:"project_usage,omitempty"`
	Events               int                       `json:"events"`
	ReceiptID            string                    `json:"receipt_id,omitempty"`
	Capabilities         OrchestratorCapabilities  `json:"capabilities"`
	Note                 string                    `json:"note"`
}

// OrchestratorReceipt is a small, safe record of one event or action.
type OrchestratorReceipt struct {
	ID          string    `json:"id"`
	Event       string    `json:"event"`
	Tool        string    `json:"tool,omitempty"`
	Decision    string    `json:"decision,omitempty"`
	Path        string    `json:"path,omitempty"`
	Model       string    `json:"model,omitempty"`
	ExitCode    int64     `json:"exit_code,omitempty"`
	FailureCode int64     `json:"failure_code,omitempty"`
	Agent       string    `json:"agent,omitempty"`
	At          time.Time `json:"at"`
}

// OrchestratorHookDecision is the Codex hook-specific decision block.
type OrchestratorHookDecision struct {
	HookEventName            string `json:"hookEventName"`
	PermissionDecision       string `json:"permissionDecision,omitempty"`
	PermissionDecisionReason string `json:"permissionDecisionReason,omitempty"`
	Decision                 string `json:"decision,omitempty"`
	Reason                   string `json:"reason,omitempty"`
}

// OrchestratorHookResult is the receipt returned for one Codex hook event.
type OrchestratorHookResult struct {
	Event        string                    `json:"event"`
	Active       bool                      `json:"active"`
	Task         string                    `json:"task,omitempty"`
	Session      string                    `json:"session,omitempty"`
	Status       string                    `json:"status,omitempty"`
	Decision     string                    `json:"decision,omitempty"`
	Reason       string                    `json:"reason,omitempty"`
	Receipt      *OrchestratorReceipt      `json:"receipt,omitempty"`
	Recovery     *OrchestratorRecoveryHint `json:"recovery,omitempty"`
	HookSpecific *OrchestratorHookDecision `json:"hookSpecificOutput,omitempty"`
}

// orchestratorTask is the persisted, private task state.
type orchestratorTask struct {
	Version              int                   `json:"version"`
	Task                 string                `json:"task"`
	Owner                string                `json:"owner"`
	Revision             string                `json:"revision"`
	Action               string                `json:"action"`
	Project              string                `json:"project"`
	Scope                []string              `json:"scope"`
	Kind                 string                `json:"kind"`
	Goal                 string                `json:"goal,omitempty"`
	Next                 string                `json:"next,omitempty"`
	Worker               string                `json:"worker,omitempty"`
	Status               string                `json:"status"`
	StateRevision        int                   `json:"state_revision"`
	ConsecutiveFailures  int                   `json:"consecutive_failures"`
	SameCauseFailures    int                   `json:"same_cause_failures"`
	Authorized           bool                  `json:"authorized"`
	StopBlocked          bool                  `json:"stop_blocked"`
	LastExitCode         int64                 `json:"last_exit_code"`
	LastFailureCode      int64                 `json:"last_failure_code"`
	OutOfScopeEdits      int                   `json:"out_of_scope_edits"`
	UsageDigest          string                `json:"usage_digest,omitempty"`
	TotalFailures        int                   `json:"total_failures"`
	AmbiguousFailures    int                   `json:"ambiguous_failures"`
	LastCause            string                `json:"last_cause,omitempty"`
	RequiresReassessment bool                  `json:"requires_reassessment"`
	DispatchCount        int                   `json:"dispatch_count"`
	Session              string                `json:"session,omitempty"`
	Events               int                   `json:"events"`
	ActiveSubagents      int                   `json:"active_subagents"`
	EditsObserved        int                   `json:"edits_observed"`
	Verified             bool                  `json:"verified"`
	Receipt              string                `json:"receipt,omitempty"`
	Evidence             string                `json:"evidence,omitempty"`
	Changed              []string              `json:"changed,omitempty"`
	Receipts             []OrchestratorReceipt `json:"receipts,omitempty"`
	ToolFingerprints     []string              `json:"tool_fingerprints,omitempty"`
	ActiveSpawns         []string              `json:"active_spawns,omitempty"`
	CreatedAt            time.Time             `json:"created_at"`
	UpdatedAt            time.Time             `json:"updated_at"`
}

// orchestratorCandidate is a staged, inactive learning candidate. It keeps
// digests instead of the private text of the host receipt and evidence.
type orchestratorCandidate struct {
	Version        int                            `json:"version"`
	Status         string                         `json:"status"`
	Source         string                         `json:"source"`
	Task           string                         `json:"task"`
	Kind           string                         `json:"kind"`
	Outcome        string                         `json:"outcome"`
	Attempts       int                            `json:"attempts"`
	ScopeFiles     int                            `json:"scope_files"`
	ReceiptDigest  string                         `json:"receipt_digest,omitempty"`
	EvidenceDigest string                         `json:"evidence_digest,omitempty"`
	CauseDigest    string                         `json:"cause_digest,omitempty"`
	Proposal       *orchestratorCandidateProposal `json:"proposal,omitempty"`
	ProposalStatus string                         `json:"proposal_status"`
	StagedAt       time.Time                      `json:"staged_at"`
	Note           string                         `json:"note"`
}

// orchestratorCandidateProposal is a deterministic route suggestion for a
// recovered task. The kernel never activates it.
type orchestratorCandidateProposal struct {
	Worker string `json:"worker"`
	Model  string `json:"model"`
	Effort string `json:"effort"`
	Reason string `json:"reason"`
}

var orchestratorEditTools = map[string]bool{
	"write": true, "edit": true, "multiedit": true, "notebookedit": true,
	"applypatch": true, "strreplaceeditor": true, "createfile": true,
	"updatefile": true, "filewrite": true, "fileedit": true,
}

var orchestratorSpawnTools = map[string]bool{
	"task": true, "agent": true, "spawnagent": true, "dispatch": true,
	"delegate": true, "subagent": true, "subagentstart": true,
}

// orchestratorObservations collects the bounded facts one action contributes
// to its local telemetry record.
type orchestratorObservations struct {
	Session          string
	Project          string
	Task             string
	State            *orchestratorTask
	PolicyDigest     string
	RequestedKind    string
	RequestedWorker  string
	RequestedAdapter string
	HookEvent        string
	Metrics          *OrchestratorMetrics
}

// Orchestrate runs one orchestrate action for a skill folder.
func Orchestrate(root, action string, raw []byte, env OrchestratorEnv) (any, error) {
	started := time.Now()
	observations := &orchestratorObservations{}
	result, err := orchestrateAction(root, action, raw, env, observations)
	writeOrchestratorTelemetry(env, action, observations, result, err, time.Since(started))
	return result, err
}

func orchestrateAction(root, action string, raw []byte, env OrchestratorEnv, observations *orchestratorObservations) (any, error) {
	switch action {
	case "route":
		return orchestrateRoute(root, raw, env, observations)
	case "hook":
		return orchestrateHook(root, raw, env, observations)
	case "begin", "pause", "resume", "fail", "finish", "status":
		return orchestrateLifecycle(root, action, raw, env, observations)
	default:
		return nil, fmt.Errorf("unknown action %q; use route, begin, pause, resume, fail, finish, status, or hook", action)
	}
}

func orchestrateRoute(root string, raw []byte, env OrchestratorEnv, observations *orchestratorObservations) (any, error) {
	policy, err := loadOrchestratorPolicy(root)
	if err != nil {
		return nil, err
	}
	input, err := decodeOrchestratorInput(raw)
	if err != nil {
		return nil, err
	}
	kind := strings.TrimSpace(input.Kind)
	if kind == "" {
		return nil, errors.New("route requires kind")
	}
	lead, ok := policy.Leads[kind]
	if !ok {
		return nil, fmt.Errorf("unknown kind %q; use %s", kind, strings.Join(orchestratorKeys(policy.Leads), ", "))
	}
	result := OrchestratorRouteResult{
		Action:       "route",
		Kind:         kind,
		Lead:         lead,
		MaxWorkers:   policy.MaxWorkers,
		Capabilities: orchestratorCapabilities(),
		Note:         orchestratorNote,
	}
	worker := strings.TrimSpace(input.Worker)
	if worker != "" {
		assignment, ok := policy.Workers[worker]
		if !ok {
			return nil, fmt.Errorf("unknown worker %q; use %s", worker, strings.Join(orchestratorKeys(policy.Workers), ", "))
		}
		result.Worker = &OrchestratorRouteWorker{Name: worker, Model: assignment.Model, Effort: assignment.Effort}
	}
	adapter, err := orchestratorAdapter(input, worker)
	if err != nil {
		return nil, err
	}
	observations.RequestedKind = kind
	observations.RequestedWorker = worker
	observations.RequestedAdapter = strings.TrimSpace(input.Adapter)
	observations.PolicyDigest = policy.Digest
	if supplied := strings.TrimSpace(input.Project); supplied != "" {
		if cleaned, projectErr := orchestratorProject(supplied); projectErr == nil {
			observations.Project = cleaned
		}
	}
	if supplied := strings.TrimSpace(input.Task); supplied != "" && stateIDPattern.MatchString(supplied) {
		observations.Task = supplied
	}
	result.Adapter = adapter
	ledger, err := orchestratorProjectLedger(env, input.Project)
	if err != nil {
		return nil, err
	}
	var workerAssignment *PolicyAssignment
	if result.Worker != nil {
		assignment := PolicyAssignment{Model: result.Worker.Model, Effort: result.Worker.Effort}
		workerAssignment = &assignment
	}
	projection, err := orchestratorProjection(input, ledger, lead, workerAssignment)
	if err != nil {
		return nil, err
	}
	result.Projection = projection
	return result, nil
}

// orchestratorProjectLedger reads the accumulated project usage under the
// private home. It never guesses a total.
func orchestratorProjectLedger(env OrchestratorEnv, project string) (*OrchestratorProjectUsage, error) {
	trimmed := strings.TrimSpace(project)
	if trimmed == "" {
		return nil, nil
	}
	cleaned, err := orchestratorProject(trimmed)
	if err != nil {
		return nil, err
	}
	home, err := orchestratorHome(env)
	if err != nil {
		return nil, err
	}
	return readOrchestratorUsage(home, cleaned)
}

const (
	orchestratorOffloadAdapter = "offload"
	orchestratorOffloadTier    = "luna-worker"
)

// orchestratorAdapter validates the optional adapter. Only the offload
// adapter with the luna-worker tier is supported. The kernel names the
// logical tier and never dispatches through it.
func orchestratorAdapter(input OrchestratorInput, worker string) (*OrchestratorRouteAdapter, error) {
	adapter := strings.TrimSpace(input.Adapter)
	if adapter == "" {
		return nil, nil
	}
	if adapter != orchestratorOffloadAdapter {
		return nil, fmt.Errorf("unsupported adapter %q; only %s is supported", adapter, orchestratorOffloadAdapter)
	}
	if worker != orchestratorOffloadTier {
		return nil, fmt.Errorf("adapter %s only supports the %s tier", orchestratorOffloadAdapter, orchestratorOffloadTier)
	}
	return &OrchestratorRouteAdapter{Name: orchestratorOffloadAdapter, LogicalTier: worker, Dispatch: "none"}, nil
}

// orchestratorProjection reports a host supplied token projection. It warns
// about the astra share of the projected tokens and enforces no quota.
// orchestratorMaxTokenCount keeps the arithmetic of a projection inside the
// range of a signed 64 bit count.
const orchestratorMaxTokenCount = 1 << 52

// orchestratorProjection reports the astra share of a proposed route.
//
// project_tokens and astra_tokens are one historical baseline pair. When both
// are absent the task project ledger is the baseline, and the two sources are
// never summed. expected_tokens is the incremental cost of the proposed
// route: it joins the denominator, and it joins the numerator exactly once
// when the route uses astra.
func orchestratorProjection(input OrchestratorInput, ledger *OrchestratorProjectUsage, lead PolicyAssignment, worker *PolicyAssignment) (*OrchestratorRouteProjection, error) {
	astraRoute := lead.Model == "gpt-6.3-astra" || (worker != nil && worker.Model == "gpt-6.3-astra")
	counts := map[string]*int64{
		"project_tokens":  input.ProjectTokens,
		"astra_tokens":    input.AstraTokens,
		"expected_tokens": input.ExpectedTokens,
	}
	for name, count := range counts {
		if count == nil {
			continue
		}
		if *count < 0 {
			return nil, fmt.Errorf("%s must be a nonnegative integer", name)
		}
		if *count > orchestratorMaxTokenCount {
			return nil, fmt.Errorf("%s exceeds the supported token count", name)
		}
	}
	hasPair := input.ProjectTokens != nil && input.AstraTokens != nil
	partialPair := (input.ProjectTokens == nil) != (input.AstraTokens == nil)
	if hasPair && *input.AstraTokens > *input.ProjectTokens {
		return nil, errors.New("astra_tokens cannot exceed project_tokens")
	}
	ledgerKnown := ledger != nil && (ledger.TotalTokens > 0 || ledger.AstraTokens > 0)
	baselineTotal := int64(0)
	baselineAstra := int64(0)
	baselineKnown := false
	switch {
	case hasPair:
		baselineTotal = *input.ProjectTokens
		baselineAstra = *input.AstraTokens
		baselineKnown = true
	case partialPair:
		baselineKnown = false
	case ledgerKnown:
		if ledger.TotalTokens > orchestratorMaxTokenCount || ledger.AstraTokens > orchestratorMaxTokenCount {
			baselineKnown = false
		} else {
			baselineTotal = ledger.TotalTokens
			baselineAstra = ledger.AstraTokens
			baselineKnown = true
		}
	}
	hasData := hasPair || partialPair || ledgerKnown || input.ExpectedTokens != nil
	if !hasData {
		if !astraRoute {
			return nil, nil
		}
		return &OrchestratorRouteProjection{Warning: "token counts are unknown; the astra share cannot be computed"}, nil
	}
	projection := &OrchestratorRouteProjection{}
	if input.ProjectTokens != nil {
		value := *input.ProjectTokens
		projection.ProjectTokens = &value
	}
	if input.AstraTokens != nil {
		value := *input.AstraTokens
		projection.AstraTokens = &value
	}
	if input.ExpectedTokens != nil {
		projection.ExpectedTokens = *input.ExpectedTokens
	}
	if !hasPair && baselineKnown {
		value := baselineTotal
		projection.ProjectTokens = &value
	}
	incremental := int64(0)
	if input.ExpectedTokens != nil {
		incremental = *input.ExpectedTokens
	}
	astraIncremental := int64(0)
	if astraRoute {
		astraIncremental = incremental
	}
	denominator := baselineTotal + incremental
	numerator := baselineAstra + astraIncremental
	complete := baselineKnown && (!astraRoute || input.ExpectedTokens != nil)
	projection.CountsComplete = complete
	if complete {
		total := denominator
		astra := numerator
		projection.TotalTokens = &total
		projection.AstraTokens = &astra
	}
	if !complete {
		projection.Warning = "token counts are unknown; the astra share cannot be computed"
		return projection, nil
	}
	if denominator == 0 {
		projection.Warning = "the projected token count is zero; the astra share is unknown"
		return projection, nil
	}
	projection.AstraSharePercent = math.Round(float64(numerator)*100/float64(denominator)*10) / 10
	threshold := denominator / 100
	if denominator%100 != 0 {
		threshold++
	}
	if numerator >= threshold {
		projection.Warning = "astra tokens are at or above 1% of the projected tokens"
	}
	return projection, nil
}
func orchestrateLifecycle(root, action string, raw []byte, env OrchestratorEnv, observations *orchestratorObservations) (any, error) {
	input, err := decodeOrchestratorInput(raw)
	if err != nil {
		return nil, err
	}
	switch action {
	case "begin":
		return orchestrateBegin(root, input, env, observations)
	case "status":
		return orchestrateStatus(root, input, env, observations)
	}
	return orchestrateMutate(root, action, input, env, observations)
}

func orchestrateBegin(root string, input OrchestratorInput, env OrchestratorEnv, observations *orchestratorObservations) (any, error) {
	policy, err := loadOrchestratorPolicy(root)
	if err != nil {
		return nil, err
	}
	if !input.Authorized {
		return nil, errors.New("begin requires authorized=true from explicit host input")
	}
	taskID := strings.TrimSpace(input.Task)
	if !stateIDPattern.MatchString(taskID) {
		return nil, errors.New("task ID must use 1-64 letters, digits, underscores, or hyphens")
	}
	owner := strings.TrimSpace(input.Owner)
	if owner == "" {
		return nil, errors.New("begin requires owner")
	}
	revision := strings.TrimSpace(input.Revision)
	if revision == "" {
		return nil, errors.New("begin requires revision")
	}
	assignment := strings.TrimSpace(input.Action)
	if assignment == "" {
		return nil, errors.New("begin requires action")
	}
	project, err := orchestratorProject(input.Project)
	if err != nil {
		return nil, err
	}
	scope, err := orchestratorScope(input.Scope)
	if err != nil {
		return nil, err
	}
	kind := strings.TrimSpace(input.Kind)
	if _, ok := policy.Leads[kind]; !ok {
		return nil, fmt.Errorf("begin requires a known kind; use %s", strings.Join(orchestratorKeys(policy.Leads), ", "))
	}
	worker := strings.TrimSpace(input.Worker)
	if worker != "" {
		if _, ok := policy.Workers[worker]; !ok {
			return nil, fmt.Errorf("unknown worker %q; use %s", worker, strings.Join(orchestratorKeys(policy.Workers), ", "))
		}
	}
	home, err := orchestratorHome(env)
	if err != nil {
		return nil, err
	}
	taskDir, err := orchestratorTaskDir(home, project)
	if err != nil {
		return nil, err
	}
	if err := ensureDirNoSymlinks(taskDir); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	state := orchestratorTask{
		Version:       orchestratorTaskVersion,
		Task:          taskID,
		Owner:         owner,
		Revision:      revision,
		Action:        assignment,
		Project:       project,
		Scope:         scope,
		Kind:          kind,
		Goal:          strings.TrimSpace(input.Goal),
		Next:          strings.TrimSpace(input.Next),
		Worker:        worker,
		Authorized:    input.Authorized,
		Status:        "active",
		StateRevision: 1,
		DispatchCount: 1,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	observations.Project = project
	observations.Task = taskID
	observations.PolicyDigest = policy.Digest
	observations.RequestedKind = kind
	observations.RequestedWorker = worker
	err = withOrchestratorLock(taskDir, taskID, func() error {
		if _, err := os.Lstat(filepath.Join(taskDir, taskID+".json")); err == nil {
			return fmt.Errorf("task %q already exists; dispatch is not repeated", taskID)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return writeJSONAtomic(taskDir, taskID+".json", state, false)
	})
	if err != nil {
		return nil, err
	}
	result := orchestratorLifecycleResult("begin", state, "")
	result.ReceiptID = orchestratorReceiptID()
	return result, nil
}

func orchestrateStatus(root string, input OrchestratorInput, env OrchestratorEnv, observations *orchestratorObservations) (any, error) {
	policy, err := loadOrchestratorPolicy(root)
	if err != nil {
		return nil, err
	}
	project, err := orchestratorProject(firstNonEmpty(input.Project, env.Project))
	if err != nil {
		return nil, err
	}
	taskID := strings.TrimSpace(input.Task)
	if !stateIDPattern.MatchString(taskID) {
		return nil, errors.New("task ID must use 1-64 letters, digits, underscores, or hyphens")
	}
	state, err := readOrchestratorTask(env, project, taskID)
	if err != nil {
		return nil, err
	}
	if err := orchestratorBinding(state, input, bindingOptional); err != nil {
		return nil, err
	}
	observations.Project = state.Project
	observations.Task = state.Task
	observations.PolicyDigest = policy.Digest
	observations.RequestedKind = state.Kind
	observations.RequestedWorker = state.Worker
	observations.State = &state
	return orchestratorLifecycleResult("status", state, ""), nil
}

func orchestrateMutate(root, action string, input OrchestratorInput, env OrchestratorEnv, observations *orchestratorObservations) (any, error) {
	policy, err := loadOrchestratorPolicy(root)
	if err != nil {
		return nil, err
	}
	project, err := orchestratorProject(firstNonEmpty(input.Project, env.Project))
	if err != nil {
		return nil, err
	}
	taskID := strings.TrimSpace(input.Task)
	if !stateIDPattern.MatchString(taskID) {
		return nil, errors.New("task ID must use 1-64 letters, digits, underscores, or hyphens")
	}
	candidate := ""
	observations.Project = project
	observations.Task = taskID
	observations.PolicyDigest = policy.Digest
	if action == "finish" {
		if err := orchestratorValidateMetrics(input.Metrics); err != nil {
			return nil, err
		}
		observations.Metrics = input.Metrics
	}
	state, err := mutateOrchestratorTask(env, project, taskID, func(current *orchestratorTask) error {
		if err := orchestratorBinding(*current, input, orchestratorBindingFor(action)); err != nil {
			return err
		}
		switch action {
		case "pause":
			if current.Status != "active" {
				return fmt.Errorf("task %q is %s; pause requires an active task", current.Task, current.Status)
			}
			current.Status = "paused"
		case "resume":
			if !input.Authorized {
				return errors.New("resume requires authorized=true from explicit host input")
			}
			if current.Status != "paused" {
				return fmt.Errorf("task %q is %s; resume requires a paused task", current.Task, current.Status)
			}
			current.Status = "active"
			current.ConsecutiveFailures = 0
			current.RequiresReassessment = false
		case "fail":
			if current.Status != "active" {
				return fmt.Errorf("task %q is %s; fail requires an active task", current.Task, current.Status)
			}
			cause := strings.TrimSpace(input.Cause)
			if cause == "" {
				return errors.New("fail requires cause")
			}
			if orchestratorAmbiguousCause(cause) {
				current.AmbiguousFailures++
			} else {
				current.TotalFailures++
				if cause == current.LastCause {
					current.ConsecutiveFailures++
					current.SameCauseFailures++
				} else {
					current.ConsecutiveFailures = 1
					current.SameCauseFailures = 1
					current.LastCause = cause
				}
				if current.ConsecutiveFailures >= 2 {
					current.Status = "paused"
					current.RequiresReassessment = true
				}
				if current.TotalFailures >= orchestratorMaxFailures {
					current.Status = "paused"
					current.RequiresReassessment = true
				}
			}
		case "finish":
			if current.Status != "active" {
				return fmt.Errorf("task %q is %s; finish requires an active task", current.Task, current.Status)
			}
			if !input.Verified {
				return errors.New("finish requires verified=true")
			}
			receipt := strings.TrimSpace(input.Receipt)
			if receipt == "" {
				return errors.New("finish requires a nonempty receipt")
			}
			evidence := strings.TrimSpace(input.Evidence)
			if evidence == "" {
				return errors.New("finish requires nonempty evidence")
			}
			var changed []string
			if len(input.Changed) > 0 {
				changed, err = orchestratorScope(input.Changed)
				if err != nil {
					return err
				}
				for _, file := range changed {
					if !orchestratorScopeContains(current.Scope, file) {
						return fmt.Errorf("changed file %q is outside the declared scope", file)
					}
				}
			} else if !orchestratorReadOnly(*current) {
				return errors.New("finish requires at least one changed file")
			}
			if input.Usage != nil {
				if input.Usage.TotalTokens < 0 || input.Usage.AstraTokens < 0 {
					return errors.New("usage token counts must be nonnegative integers")
				}
				current.UsageDigest = orchestratorDigest(fmt.Sprintf("%d|%d", input.Usage.TotalTokens, input.Usage.AstraTokens))
			}
			current.Status = "complete"
			current.Verified = true
			current.Receipt = receipt
			current.Evidence = evidence
			current.Changed = changed
		default:
			return fmt.Errorf("unknown action %q", action)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	observations.State = &state
	observations.RequestedKind = state.Kind
	observations.RequestedWorker = state.Worker
	if action == "finish" && state.Status == "complete" {
		path, err := stageOrchestratorCandidate(env, policy, state)
		if err != nil {
			return nil, err
		}
		candidate = path
	}
	result := orchestratorLifecycleResult(action, state, candidate)
	result.ReceiptID = orchestratorReceiptID()
	if action == "finish" && state.Status == "complete" && input.Usage != nil {
		usage, err := applyOrchestratorUsage(env, project, taskID, *input.Usage)
		if err != nil {
			return nil, err
		}
		result.ProjectUsage = usage
	}
	return result, nil
}
func orchestratorLifecycleResult(action string, state orchestratorTask, candidate string) OrchestratorLifecycleResult {
	return OrchestratorLifecycleResult{
		Action:               action,
		Task:                 state.Task,
		Status:               state.Status,
		Revision:             state.Revision,
		Kind:                 state.Kind,
		Scope:                state.Scope,
		ConsecutiveFailures:  state.ConsecutiveFailures,
		TotalFailures:        state.TotalFailures,
		RequiresReassessment: state.RequiresReassessment,
		Ambiguous:            state.AmbiguousFailures > 0,
		Escalation:           "none",
		Dispatch:             "none",
		Verified:             state.Verified,
		Receipt:              state.Receipt,
		Evidence:             state.Evidence,
		Changed:              state.Changed,
		LearningCandidate:    candidate,
		Events:               state.Events,
		Capabilities:         orchestratorCapabilities(),
		Note:                 orchestratorNote,
	}
}

func orchestratorCapabilities() OrchestratorCapabilities {
	return OrchestratorCapabilities{
		Dispatch:                      false,
		Permission:                    false,
		Execution:                     false,
		ModelLabelsAreRecommendations: true,
	}
}

// orchestratorBindingMode states how strictly an action must bind to the task.
type orchestratorBindingMode int

const (
	bindingOptional orchestratorBindingMode = iota
	bindingOwner
	bindingFull
)

func orchestratorBindingFor(action string) orchestratorBindingMode {
	switch action {
	case "resume", "finish":
		return bindingFull
	case "pause", "fail":
		return bindingOwner
	default:
		return bindingOptional
	}
}

func orchestratorBinding(state orchestratorTask, input OrchestratorInput, mode orchestratorBindingMode) error {
	mismatch := func(field string) error {
		return fmt.Errorf("task %q %s mismatch", state.Task, field)
	}
	missing := func(field string) error {
		return fmt.Errorf("task %q requires %s", state.Task, field)
	}
	owner := strings.TrimSpace(input.Owner)
	revision := strings.TrimSpace(input.Revision)
	assignment := strings.TrimSpace(input.Action)
	kind := strings.TrimSpace(input.Kind)
	project := strings.TrimSpace(input.Project)
	if owner != "" && owner != state.Owner {
		return mismatch("owner")
	}
	if revision != "" && revision != state.Revision {
		return mismatch("revision")
	}
	if assignment != "" && assignment != state.Action {
		return mismatch("action")
	}
	if kind != "" && kind != state.Kind {
		return mismatch("kind")
	}
	if project != "" {
		cleaned, err := orchestratorProject(project)
		if err != nil {
			return err
		}
		if cleaned != state.Project {
			return mismatch("project")
		}
	}
	if len(input.Scope) > 0 {
		scope, err := orchestratorScope(input.Scope)
		if err != nil {
			return err
		}
		if !orchestratorSameScope(scope, state.Scope) {
			return mismatch("scope")
		}
	}
	if mode == bindingOwner || mode == bindingFull {
		if owner == "" {
			return missing("owner")
		}
	}
	if mode == bindingFull {
		if revision == "" {
			return missing("revision")
		}
		if assignment == "" {
			return missing("action")
		}
		if project == "" {
			return missing("project")
		}
		if len(input.Scope) == 0 {
			return missing("scope")
		}
	}
	return nil
}

// orchestratorAmbiguousCause reports transport ambiguity. An ambiguous cause
// is never counted as a confirmed failure and never escalates.
func orchestratorAmbiguousCause(cause string) bool {
	lowered := strings.ToLower(cause)
	for _, marker := range []string{"timeout", "timed out", "transport", "network", "connection", "unreachable", "interrupted", "reset", "unknown", "ambiguous", "no response"} {
		if strings.Contains(lowered, marker) {
			return true
		}
	}
	return false
}

func orchestratorScope(values []string) ([]string, error) {
	if len(values) == 0 {
		return nil, errors.New("scope must list at least one relative file")
	}
	if len(values) > orchestratorMaxScopeFiles {
		return nil, fmt.Errorf("scope exceeds the limit of %d files", orchestratorMaxScopeFiles)
	}
	seen := map[string]bool{}
	result := make([]string, 0, len(values))
	for _, value := range values {
		cleaned := strings.TrimSpace(filepath.ToSlash(value))
		if err := validatePath(cleaned); err != nil {
			return nil, fmt.Errorf("scope %w", err)
		}
		if seen[cleaned] {
			return nil, fmt.Errorf("scope contains duplicate path %q", cleaned)
		}
		seen[cleaned] = true
		result = append(result, cleaned)
	}
	return result, nil
}

func orchestratorScopeContains(scope []string, relative string) bool {
	for _, entry := range scope {
		if entry == relative || strings.HasPrefix(relative, entry+"/") {
			return true
		}
	}
	return false
}

func orchestratorProject(project string) (string, error) {
	cleaned := strings.TrimSpace(project)
	if cleaned == "" {
		return "", errors.New("project must be an absolute path")
	}
	if !filepath.IsAbs(cleaned) {
		return "", errors.New("project must be an absolute path")
	}
	cleaned = filepath.Clean(cleaned)
	info, err := os.Stat(cleaned)
	if err != nil {
		return "", fmt.Errorf("project directory: %w", err)
	}
	if !info.IsDir() {
		return "", errors.New("project must be a directory")
	}
	return cleaned, nil
}

func orchestratorHome(env OrchestratorEnv) (string, error) {
	home := strings.TrimSpace(env.Home)
	if home == "" {
		home = strings.TrimSpace(os.Getenv("LITE_SKILL_HOME"))
	}
	if home == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		home = filepath.Join(base, "lite-skill")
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

func orchestratorTaskDir(home, project string) (string, error) {
	sum := sha256.Sum256([]byte(project))
	return filepath.Join(home, "orchestrator", "tasks", hex.EncodeToString(sum[:8])), nil
}

func withOrchestratorLock(taskDir, taskID string, fn func() error) error {
	lockPath := filepath.Join(taskDir, taskID+".lock")
	for attempt := 0; attempt < orchestratorLockAttempts; attempt++ {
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
			if info, statErr := os.Stat(lockPath); statErr == nil && time.Since(info.ModTime()) > orchestratorStaleLock {
				os.Remove(lockPath)
				continue
			}
		}
		time.Sleep(orchestratorLockDelay)
	}
	return fmt.Errorf("task %q state is locked by another writer", taskID)
}

func readOrchestratorTask(env OrchestratorEnv, project, taskID string) (orchestratorTask, error) {
	home, err := orchestratorHome(env)
	if err != nil {
		return orchestratorTask{}, err
	}
	taskDir, err := orchestratorTaskDir(home, project)
	if err != nil {
		return orchestratorTask{}, err
	}
	return loadOrchestratorTaskFile(taskDir, taskID)
}

func loadOrchestratorTaskFile(taskDir, taskID string) (orchestratorTask, error) {
	data, err := readRegularNoSymlink(taskDir, taskID+".json", 1<<20)
	if errors.Is(err, os.ErrNotExist) {
		return orchestratorTask{}, fmt.Errorf("%w: %q", errOrchestratorTaskMissing, taskID)
	}
	if err != nil {
		return orchestratorTask{}, err
	}
	var state orchestratorTask
	if err := json.Unmarshal(data, &state); err != nil {
		return orchestratorTask{}, fmt.Errorf("decode task %q state: %w", taskID, err)
	}
	if state.Version != orchestratorTaskVersion || state.Task == "" {
		return orchestratorTask{}, fmt.Errorf("task %q state is unsupported or malformed", taskID)
	}
	return state, nil
}

func mutateOrchestratorTask(env OrchestratorEnv, project, taskID string, fn func(*orchestratorTask) error) (orchestratorTask, error) {
	home, err := orchestratorHome(env)
	if err != nil {
		return orchestratorTask{}, err
	}
	taskDir, err := orchestratorTaskDir(home, project)
	if err != nil {
		return orchestratorTask{}, err
	}
	if err := ensureDirNoSymlinks(taskDir); err != nil {
		return orchestratorTask{}, err
	}
	var result orchestratorTask
	err = withOrchestratorLock(taskDir, taskID, func() error {
		state, err := loadOrchestratorTaskFile(taskDir, taskID)
		if err != nil {
			return err
		}
		if err := fn(&state); err != nil {
			return err
		}
		state.UpdatedAt = time.Now().UTC()
		state.StateRevision++
		if err := writeJSONAtomic(taskDir, taskID+".json", state, true); err != nil {
			return err
		}
		result = state
		return nil
	})
	if err != nil {
		return orchestratorTask{}, err
	}
	return result, nil
}
func stageOrchestratorCandidate(env OrchestratorEnv, policy Policy, state orchestratorTask) (string, error) {
	home, err := orchestratorHome(env)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, "orchestrator", "candidates")
	if err := ensureDirNoSymlinks(dir); err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(state.Project))
	name := state.Task + "-" + hex.EncodeToString(sum[:4]) + ".json"
	candidate := orchestratorCandidate{
		Version:        orchestratorTaskVersion,
		Status:         "inactive",
		Source:         "lite-skill orchestrate",
		Task:           state.Task,
		Kind:           state.Kind,
		Outcome:        "verified",
		Attempts:       state.TotalFailures,
		ScopeFiles:     len(state.Scope),
		ReceiptDigest:  orchestratorDigest(state.Receipt),
		EvidenceDigest: orchestratorDigest(state.Evidence),
		CauseDigest:    orchestratorDigest(state.LastCause),
		StagedAt:       time.Now().UTC(),
		Note:           "Inactive candidate. Manual review is required; the kernel never activates it.",
	}
	proposal, status := orchestratorCandidateProposalFor(policy, state)
	candidate.Proposal = proposal
	candidate.ProposalStatus = status
	if err := writeJSONAtomic(dir, name, candidate, true); err != nil {
		return "", err
	}
	return filepath.Join(dir, name), nil
}

// orchestratorUsagePath is the project ledger file under the private home.
func orchestratorUsagePath(home, project string) string {
	sum := sha256.Sum256([]byte(project))
	return filepath.Join(home, "orchestrator", "usage", hex.EncodeToString(sum[:8])+".json")
}

func readOrchestratorUsage(home, project string) (*OrchestratorProjectUsage, error) {
	path := orchestratorUsagePath(home, project)
	data, err := readRegularNoSymlink(filepath.Dir(path), filepath.Base(path), 1<<20)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var usage OrchestratorProjectUsage
	if err := json.Unmarshal(data, &usage); err != nil {
		return nil, fmt.Errorf("decode project usage: %w", err)
	}
	return &usage, nil
}

// applyOrchestratorUsage adds one host receipt to the project totals. The
// same receipt is never counted twice.
func applyOrchestratorUsage(env OrchestratorEnv, project, taskID string, usage OrchestratorUsage) (*OrchestratorProjectUsage, error) {
	if usage.TotalTokens < 0 || usage.AstraTokens < 0 {
		return nil, errors.New("usage token counts must be nonnegative integers")
	}
	home, err := orchestratorHome(env)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(home, "orchestrator", "usage")
	if err := ensureDirNoSymlinks(dir); err != nil {
		return nil, err
	}
	key := taskID + "|" + orchestratorDigest(fmt.Sprintf("%d|%d", usage.TotalTokens, usage.AstraTokens))
	var result *OrchestratorProjectUsage
	err = withOrchestratorLock(dir, "usage", func() error {
		current, err := readOrchestratorUsage(home, project)
		if err != nil {
			return err
		}
		if current == nil {
			current = &OrchestratorProjectUsage{Version: orchestratorTaskVersion}
		}
		for _, entry := range current.Applied {
			if entry.Key == key {
				result = current
				return nil
			}
		}
		current.TotalTokens += usage.TotalTokens
		current.AstraTokens += usage.AstraTokens
		current.Applied = append(current.Applied, OrchestratorUsageEntry{Key: key, Task: taskID, Tokens: usage.TotalTokens, Astra: usage.AstraTokens})
		if len(current.Applied) > 256 {
			current.Applied = current.Applied[len(current.Applied)-256:]
		}
		if err := writeJSONAtomic(dir, filepath.Base(orchestratorUsagePath(home, project)), current, true); err != nil {
			return err
		}
		result = current
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// orchestratorDigest replaces private text with a one way digest so a staged
// candidate keeps no readable receipt, evidence or cause.
func orchestratorDigest(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(trimmed))
	return hex.EncodeToString(sum[:])
}

// orchestratorCandidateProposalFor proposes a concrete route after a repeated
// same cause failure on the luna tier. The proposal is regression-checked
// against the current policy before it is staged.
func orchestratorCandidateProposalFor(policy Policy, state orchestratorTask) (*orchestratorCandidateProposal, string) {
	if state.SameCauseFailures < 2 || strings.TrimSpace(state.LastCause) == "" {
		return nil, "not_applicable"
	}
	if !orchestratorUsesLunaTier(policy, state) {
		return nil, "not_applicable"
	}
	assignment, ok := policy.Workers[orchestratorProposalWorker]
	if !ok || assignment != (PolicyAssignment{Model: "gpt-6.2-sol", Effort: "medium"}) {
		return nil, "rejected_by_policy"
	}
	return &orchestratorCandidateProposal{
		Worker: orchestratorProposalWorker,
		Model:  assignment.Model,
		Effort: assignment.Effort,
		Reason: "the same cause failed twice on the luna tier",
	}, "proposed"
}

func orchestratorUsesLunaTier(policy Policy, state orchestratorTask) bool {
	if state.Worker != "" {
		return state.Worker == "luna-worker"
	}
	if lead, ok := policy.Leads[state.Kind]; ok {
		return lead.Model == "gpt-6-luna"
	}
	return false
}

func orchestratorReceiptID() string {
	buffer := make([]byte, 8)
	if _, err := rand.Read(buffer); err != nil {
		return fmt.Sprintf("receipt-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buffer)
}

func decodeOrchestratorInput(raw []byte) (OrchestratorInput, error) {
	var input OrchestratorInput
	if len(bytes.TrimSpace(raw)) == 0 {
		return input, errors.New("JSON input is required")
	}
	if err := decodeArgs(json.RawMessage(raw), &input); err != nil {
		return input, err
	}
	return input, nil
}

func loadOrchestratorPolicy(root string) (Policy, error) {
	var policy Policy
	if _, err := Check(root, "preflight"); err != nil {
		return policy, fmt.Errorf("preflight check failed: %w", err)
	}
	if _, err := Check(root, "complete"); err != nil {
		return policy, fmt.Errorf("completion check failed: %w", err)
	}
	absRoot, manifest, err := LoadManifest(root)
	if err != nil {
		return policy, err
	}
	data, err := manifest.ReadDeclared(absRoot, orchestratorPolicyFile)
	if err != nil {
		return policy, fmt.Errorf("%s must be declared in %s: %w", orchestratorPolicyFile, ManifestName, err)
	}
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	locked := false
	for _, phase := range []PhaseRules{manifest.Preflight, manifest.Completion} {
		expected, ok := phase.SHA256[orchestratorPolicyFile]
		if !ok {
			continue
		}
		locked = true
		if expected != digest {
			return policy, fmt.Errorf("%s does not match the hash locked in %s", orchestratorPolicyFile, ManifestName)
		}
	}
	if !locked {
		return policy, fmt.Errorf("%s is not hash-locked in %s", orchestratorPolicyFile, ManifestName)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&policy); err != nil {
		return policy, fmt.Errorf("decode %s: %w", orchestratorPolicyFile, err)
	}
	var extra any
	if err := decoder.Decode(&extra); err == nil {
		return policy, fmt.Errorf("%s must contain exactly one JSON object", orchestratorPolicyFile)
	}
	if err := validateOrchestratorPolicy(policy); err != nil {
		return policy, err
	}
	policy.Digest = digest
	return policy, nil
}

func validateOrchestratorPolicy(policy Policy) error {
	if policy.Version != 1 {
		return fmt.Errorf("%s version must be 1", orchestratorPolicyFile)
	}
	if policy.MaxWorkers < 1 || policy.MaxWorkers > 8 {
		return fmt.Errorf("%s max_workers must be between 1 and 8", orchestratorPolicyFile)
	}
	if err := orchestratorPolicyTable("leads", policy.Leads, frozenPolicyLeads); err != nil {
		return err
	}
	return orchestratorPolicyTable("workers", policy.Workers, frozenPolicyWorkers)
}

func orchestratorPolicyTable(label string, actual, expected map[string]PolicyAssignment) error {
	if len(actual) != len(expected) {
		return fmt.Errorf("%s %s must declare exactly %d entries", orchestratorPolicyFile, label, len(expected))
	}
	for name, want := range expected {
		got, ok := actual[name]
		if !ok {
			return fmt.Errorf("%s %s is missing %q", orchestratorPolicyFile, label, name)
		}
		if !knownOrchestratorModels[got.Model] {
			return fmt.Errorf("%s %s %q uses an unknown model %q", orchestratorPolicyFile, label, name, got.Model)
		}
		if !knownOrchestratorEfforts[got.Effort] {
			return fmt.Errorf("%s %s %q uses an unknown effort %q", orchestratorPolicyFile, label, name, got.Effort)
		}
		if got != want {
			return fmt.Errorf("%s %s %q must use model %q with effort %q", orchestratorPolicyFile, label, name, want.Model, want.Effort)
		}
	}
	return nil
}

func orchestratorKeys(values map[string]PolicyAssignment) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// codexEvent is the parsed, minimal view of one Codex hook payload.
type codexEvent struct {
	name           string
	session        string
	tool           string
	input          map[string]any
	model          string
	effort         string
	fingerprint    string
	agentID        string
	exitCode       int64
	hasExitCode    bool
	failureCode    int64
	hasFailureCode bool
	stopHookActive bool
	explicitStop   bool
}

// OrchestratorRecoveryHint is a compact pointer to the saved checkpoint of
// the task. It never restates the routing rules.
type OrchestratorRecoveryHint struct {
	Task                     string `json:"task"`
	Status                   string `json:"status"`
	Next                     string `json:"next,omitempty"`
	ScopeFiles               int    `json:"scope_files"`
	ResumeNeedsAuthorization bool   `json:"resume_needs_authorization"`
}

// orchestratorVerdict is the guard decision for one tool call.
type orchestratorVerdict struct {
	decision string
	reason   string
	tool     string
	path     string
	model    string
}

var errOrchestratorTaskMissing = errors.New("orchestrator task not found")

// orchestratorReadOnly reports a read-only assignment. Such a task may
// finish without changed files and never allows edits.
func orchestratorReadOnly(state orchestratorTask) bool {
	return strings.EqualFold(state.Action, "inspect")
}

func orchestratorSameScope(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	seen := map[string]bool{}
	for _, file := range left {
		seen[file] = true
	}
	for _, file := range right {
		if !seen[file] {
			return false
		}
	}
	return true
}

// orchestrateHook answers one Codex hook event. An unbound hook is a no-op.
// A bound hook that cannot be evaluated fails closed with a Codex
// hook-specific deny instead of silently allowing the tool call.
func orchestrateHook(root string, raw []byte, env OrchestratorEnv, observations *orchestratorObservations) (any, error) {
	taskID := strings.TrimSpace(env.Task)
	if taskID == "" {
		return OrchestratorHookResult{Event: "none", Active: false, Reason: "no_task_binding"}, nil
	}
	if !stateIDPattern.MatchString(taskID) {
		return nil, errors.New("task ID must use 1-64 letters, digits, underscores, or hyphens")
	}
	event, err := parseCodexEvent(raw)
	if err != nil {
		return orchestratorDeny(taskID, "unknown", "malformed event: "+err.Error()), nil
	}
	observations.Session = event.session
	observations.HookEvent = event.name
	switch event.name {
	case "SessionStart", "PreToolUse", "PostToolUse", "SubagentStart", "SubagentStop", "PreCompact", "Stop":
	default:
		return orchestratorDeny(taskID, "unknown", "unsupported event "+event.name), nil
	}
	project := strings.TrimSpace(env.Project)
	if project == "" || !filepath.IsAbs(project) {
		if event.name == "PreToolUse" {
			return orchestratorDeny(taskID, "unbound", "task is not bound to a project"), nil
		}
		return OrchestratorHookResult{Event: event.name, Active: false, Reason: "no_project_binding"}, nil
	}
	project = filepath.Clean(project)
	state, err := readOrchestratorTask(env, project, taskID)
	if err != nil {
		if errors.Is(err, errOrchestratorTaskMissing) {
			if event.name == "PreToolUse" {
				return orchestratorDeny(taskID, "missing", "task is missing"), nil
			}
			return OrchestratorHookResult{Event: event.name, Active: false, Reason: "unknown_task"}, nil
		}
		if event.name == "PreToolUse" {
			return orchestratorDeny(taskID, "invalid", "task state cannot be validated"), nil
		}
		return nil, err
	}
	observations.Project = state.Project
	observations.Task = state.Task
	observations.State = &state
	if state.Status != "active" {
		if event.name == "PreToolUse" {
			return orchestratorDeny(taskID, state.Status, "task is "+state.Status), nil
		}
		return OrchestratorHookResult{Event: event.name, Active: false, Task: taskID, Status: state.Status, Reason: "task_not_active"}, nil
	}
	if event.name != "SessionStart" && state.Session != "" && event.session != state.Session {
		if event.name == "PreToolUse" {
			return orchestratorDeny(taskID, state.Status, "event session does not match the task session"), nil
		}
		return OrchestratorHookResult{Event: event.name, Active: false, Task: taskID, Session: event.session, Status: state.Status, Reason: "session_mismatch"}, nil
	}
	if event.name == "PreToolUse" {
		return orchestrateGuard(root, env, project, taskID, state, event)
	}
	if event.name == "Stop" {
		return orchestrateStop(env, project, taskID, state, event)
	}
	return orchestrateObserve(env, project, taskID, state, event)
}

func orchestratorDeny(taskID, status, reason string) OrchestratorHookResult {
	return OrchestratorHookResult{
		Event:    "PreToolUse",
		Active:   true,
		Task:     taskID,
		Status:   status,
		Decision: "deny",
		Reason:   reason,
		HookSpecific: &OrchestratorHookDecision{
			HookEventName:            "PreToolUse",
			PermissionDecision:       "deny",
			PermissionDecisionReason: reason,
		},
	}
}

// orchestrateGuard decides one tool call and records it under the same lock,
// so a replayed or concurrent call cannot be allowed twice.
func orchestrateGuard(root string, env OrchestratorEnv, project, taskID string, state orchestratorTask, event codexEvent) (any, error) {
	policy, policyErr := loadOrchestratorPolicy(root)
	var receipt OrchestratorReceipt
	verdict := orchestratorVerdict{decision: "allow", reason: "tool is not statically guarded", tool: orchestratorNormalizeTool(event.tool), model: event.model}
	_, err := mutateOrchestratorTask(env, project, taskID, func(current *orchestratorTask) error {
		decided := verdict
		if policyErr != nil {
			decided.decision = "deny"
			decided.reason = "routing policy validation failed"
		} else {
			decided = orchestratorGuardVerdict(policy, *current, event)
			if decided.decision == "allow" && event.fingerprint != "" && orchestratorFingerprintSeen(current.ToolFingerprints, event.fingerprint) {
				decided.decision = "deny"
				decided.reason = "duplicate or replayed tool call"
			}
		}
		receipt = OrchestratorReceipt{ID: orchestratorReceiptID(), Event: event.name, Tool: decided.tool, Decision: decided.decision, Path: decided.path, Model: decided.model, At: time.Now().UTC()}
		if current.Session == "" && event.session != "" {
			current.Session = event.session
		}
		current.Events++
		current.Receipts = appendOrchestratorReceipt(current.Receipts, receipt)
		if decided.decision == "allow" && event.fingerprint != "" {
			current.ToolFingerprints = appendOrchestratorFingerprint(current.ToolFingerprints, event.fingerprint)
		}
		verdict = decided
		return nil
	})
	if err != nil {
		return orchestratorDeny(taskID, state.Status, "guard state is unavailable"), nil
	}
	result := OrchestratorHookResult{
		Event:    event.name,
		Active:   true,
		Task:     taskID,
		Session:  event.session,
		Status:   state.Status,
		Decision: verdict.decision,
		Reason:   verdict.reason,
		Receipt:  &receipt,
	}
	if verdict.decision == "deny" {
		result.HookSpecific = &OrchestratorHookDecision{
			HookEventName:            event.name,
			PermissionDecision:       "deny",
			PermissionDecisionReason: verdict.reason,
		}
	}
	return result, nil
}
func orchestrateObserve(env OrchestratorEnv, project, taskID string, state orchestratorTask, event codexEvent) (any, error) {
	tool := orchestratorNormalizeTool(event.tool)
	relative := ""
	inScope := false
	outOfScope := false
	if paths, err := orchestratorEventPaths(event.input); err == nil && len(paths) > 0 {
		for _, target := range paths {
			cleaned, ok := orchestratorRelativePath(state.Project, target)
			if !ok {
				outOfScope = true
				continue
			}
			if relative == "" {
				relative = cleaned
			}
			if !orchestratorScopeContains(state.Scope, cleaned) {
				outOfScope = true
			} else {
				inScope = true
			}
		}
	}
	agent := orchestratorAgentDigest(event.agentID)
	receipt := OrchestratorReceipt{ID: orchestratorReceiptID(), Event: event.name, Tool: tool, Decision: "observe", Path: relative, Model: event.model, ExitCode: event.exitCode, FailureCode: event.failureCode, Agent: agent, At: time.Now().UTC()}
	updated, err := mutateOrchestratorTask(env, project, taskID, func(current *orchestratorTask) error {
		current.Events++
		current.Receipts = appendOrchestratorReceipt(current.Receipts, receipt)
		if event.hasExitCode {
			current.LastExitCode = event.exitCode
		}
		if event.hasFailureCode {
			current.LastFailureCode = event.failureCode
		}
		switch event.name {
		case "SessionStart":
			if event.session != "" {
				current.Session = event.session
			}
		case "SubagentStart":
			if current.ActiveSubagents < 16 {
				current.ActiveSubagents++
			}
			current.ActiveSpawns = orchestratorRecordSpawn(current.ActiveSpawns, event.model, event.effort, agent)
		case "SubagentStop":
			if current.ActiveSubagents > 0 {
				current.ActiveSubagents--
			}
			current.ActiveSpawns = orchestratorReleaseSpawn(current.ActiveSpawns, event.model, event.effort, agent)
		case "PostToolUse":
			if inScope {
				current.EditsObserved++
			}
			if outOfScope {
				current.OutOfScopeEdits++
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	result := OrchestratorHookResult{
		Event:    event.name,
		Active:   true,
		Task:     taskID,
		Session:  event.session,
		Status:   updated.Status,
		Decision: "observe",
		Receipt:  &receipt,
	}
	if outOfScope {
		result.Reason = "an edit outside the declared scope was observed"
	}
	if event.name == "SessionStart" || event.name == "PreCompact" {
		result.Recovery = orchestratorRecoveryHint(updated)
	}
	return result, nil
}

// orchestrateStop blocks the stop once when the bound task still has a next
// step. It respects an active stop hook, an explicit stop and a task that is
// no longer active.
func orchestrateStop(env OrchestratorEnv, project, taskID string, state orchestratorTask, event codexEvent) (any, error) {
	observe := func(reason string) (any, error) {
		result := OrchestratorHookResult{
			Event:    event.name,
			Active:   true,
			Task:     taskID,
			Session:  event.session,
			Status:   state.Status,
			Decision: "observe",
			Reason:   reason,
		}
		if event.name == "PreCompact" {
			result.Recovery = orchestratorRecoveryHint(state)
		}
		return result, nil
	}
	if !state.Authorized {
		return observe("the task was not authorized")
	}
	if state.StopBlocked {
		return observe("the stop was already blocked once")
	}
	if event.stopHookActive {
		return observe("the stop hook is already active")
	}
	if event.explicitStop {
		return observe("the stop was requested explicitly")
	}
	if strings.TrimSpace(state.Next) == "" {
		return observe("the task has no next step")
	}
	reason := "task " + taskID + " still has a next step"
	updated, err := mutateOrchestratorTask(env, project, taskID, func(current *orchestratorTask) error {
		current.StopBlocked = true
		current.Events++
		return nil
	})
	if err != nil {
		return nil, err
	}
	return OrchestratorHookResult{
		Event:    event.name,
		Active:   true,
		Task:     taskID,
		Session:  event.session,
		Status:   updated.Status,
		Decision: "block",
		Reason:   reason,
		HookSpecific: &OrchestratorHookDecision{
			HookEventName: "Stop",
			Decision:      "block",
			Reason:        reason,
		},
	}, nil
}

// orchestratorRecoveryHint points at the saved checkpoint of the task
// without restating any rule.
func orchestratorRecoveryHint(state orchestratorTask) *OrchestratorRecoveryHint {
	return &OrchestratorRecoveryHint{
		Task:                     state.Task,
		Status:                   state.Status,
		Next:                     strings.TrimSpace(state.Next),
		ScopeFiles:               len(state.Scope),
		ResumeNeedsAuthorization: true,
	}
}

// orchestratorAgentDigest keeps a digest of the agent identity instead of the
// identifier itself.
func orchestratorAgentDigest(agentID string) string {
	trimmed := strings.TrimSpace(agentID)
	if trimmed == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(trimmed))
	return hex.EncodeToString(sum[:8])
}

// orchestratorGuardVerdict decides one tool call against the locked task.
func orchestratorGuardVerdict(policy Policy, state orchestratorTask, event codexEvent) orchestratorVerdict {
	tool := orchestratorNormalizeTool(event.tool)
	deny := func(reason string) orchestratorVerdict {
		return orchestratorVerdict{decision: "deny", reason: reason, tool: tool, model: event.model}
	}
	if _, err := orchestratorScope(state.Scope); err != nil {
		return deny("the task scope is invalid")
	}
	paths, err := orchestratorEventPaths(event.input)
	if err != nil {
		return deny(err.Error())
	}
	if orchestratorReadOnly(state) {
		if orchestratorEditTools[tool] || len(paths) > 0 {
			return deny("a read-only assignment does not allow edits")
		}
	}
	if len(paths) > 0 {
		for _, target := range paths {
			relative, ok := orchestratorRelativePath(state.Project, target)
			if !ok {
				return deny("edit target is outside the project")
			}
			if !orchestratorScopeContains(state.Scope, relative) {
				return orchestratorVerdict{decision: "deny", reason: "edit target is outside the declared scope", tool: tool, path: relative, model: event.model}
			}
		}
		return orchestratorVerdict{decision: "allow", reason: "edit target is inside the declared scope", tool: tool, path: orchestratorRelativeOf(state.Project, paths[0]), model: event.model}
	}
	if orchestratorEditTools[tool] {
		return deny("edit tool does not name a file")
	}
	if orchestratorSpawnTools[tool] {
		return orchestratorSpawnVerdict(policy, state, event)
	}
	return orchestratorVerdict{decision: "allow", reason: "tool is not statically guarded", tool: tool, model: event.model}
}

// orchestratorSpawnVerdict checks an explicit spawn against the worker that
// the task actually assigned. The payload never selects the worker.
func orchestratorSpawnVerdict(policy Policy, state orchestratorTask, event codexEvent) orchestratorVerdict {
	tool := orchestratorNormalizeTool(event.tool)
	model := strings.TrimSpace(event.model)
	effort := strings.TrimSpace(event.effort)
	deny := func(reason string) orchestratorVerdict {
		return orchestratorVerdict{decision: "deny", reason: reason, tool: tool, model: model}
	}
	if model == "" {
		return deny("spawn request does not name a model")
	}
	if state.Worker != "" {
		assignment, ok := policy.Workers[state.Worker]
		if !ok {
			return deny("the assigned worker is not defined by the routing policy")
		}
		if effort == "" {
			return deny("spawn request does not name a reasoning effort")
		}
		if model != assignment.Model {
			return deny("spawn model does not match the assigned worker")
		}
		if effort != assignment.Effort {
			return deny("spawn effort does not match the assigned worker")
		}
	} else {
		allowed := orchestratorAllowedEfforts(policy, state)
		efforts, ok := allowed[model]
		if !ok {
			return deny("spawn model is not assigned to this task")
		}
		if effort != "" && !efforts[effort] {
			return deny("spawn effort is not assigned to this task")
		}
	}
	if len(state.ActiveSpawns) >= policy.MaxWorkers {
		return deny("worker budget is exhausted")
	}
	if orchestratorSpawnActive(state.ActiveSpawns, model, effort) {
		return deny("a worker with this model is already running")
	}
	return orchestratorVerdict{decision: "allow", reason: "spawn request matches the assigned routing", tool: tool, model: model}
}

// orchestratorAllowedEfforts maps every model this task may use to the
// reasoning efforts that model accepts for this task.
func orchestratorAllowedEfforts(policy Policy, state orchestratorTask) map[string]map[string]bool {
	allowed := map[string]map[string]bool{}
	add := func(model, effort string) {
		if allowed[model] == nil {
			allowed[model] = map[string]bool{}
		}
		allowed[model][effort] = true
	}
	if lead, ok := policy.Leads[state.Kind]; ok {
		add(lead.Model, lead.Effort)
	}
	for name, worker := range policy.Workers {
		if state.Worker != "" && name != state.Worker {
			continue
		}
		add(worker.Model, worker.Effort)
	}
	return allowed
}

func orchestratorSpawnKey(model, effort string) string {
	return model + "|" + effort
}

func orchestratorSpawnEntry(model, effort, agent string) string {
	return model + "|" + effort + "|" + agent
}

func orchestratorSpawnActive(active []string, model, effort string) bool {
	key := orchestratorSpawnKey(model, effort)
	for _, entry := range active {
		if entry == key || strings.HasPrefix(entry, key+"|") {
			return true
		}
		if effort == "" && strings.HasPrefix(entry, model+"|") {
			return true
		}
	}
	return false
}

func orchestratorRecordSpawn(active []string, model, effort, agent string) []string {
	if model == "" {
		return appendOrchestratorSpawn(active, "unspecified||"+agent)
	}
	entry := orchestratorSpawnEntry(model, effort, agent)
	for _, current := range active {
		if current == entry {
			return active
		}
		if agent != "" && strings.HasSuffix(current, "|"+agent) {
			return active
		}
	}
	return appendOrchestratorSpawn(active, entry)
}

func orchestratorReleaseSpawn(active []string, model, effort, agent string) []string {
	if len(active) == 0 {
		return active
	}
	if agent != "" {
		for index, entry := range active {
			if strings.HasSuffix(entry, "|"+agent) {
				return append(active[:index], active[index+1:]...)
			}
		}
	}
	key := orchestratorSpawnKey(model, effort)
	for index, entry := range active {
		if entry == key || strings.HasPrefix(entry, key+"|") {
			return append(active[:index], active[index+1:]...)
		}
	}
	return append(active[:len(active)-1], active[len(active):]...)
}

func appendOrchestratorSpawn(active []string, key string) []string {
	active = append(active, key)
	if len(active) > 16 {
		active = active[len(active)-16:]
	}
	return active
}

func orchestratorFingerprintSeen(fingerprints []string, fingerprint string) bool {
	for _, entry := range fingerprints {
		if entry == fingerprint {
			return true
		}
	}
	return false
}

func appendOrchestratorFingerprint(fingerprints []string, fingerprint string) []string {
	fingerprints = append(fingerprints, fingerprint)
	if len(fingerprints) > 16 {
		fingerprints = fingerprints[len(fingerprints)-16:]
	}
	return fingerprints
}

func orchestratorRelativeOf(project, target string) string {
	relative, ok := orchestratorRelativePath(project, target)
	if !ok {
		return ""
	}
	return relative
}

// orchestratorEventPaths returns every file the call may touch, including the
// paths of a Codex apply_patch payload.
func orchestratorEventPaths(input map[string]any) ([]string, error) {
	paths := []string{}
	for _, key := range []string{"file_path", "filePath", "path", "notebook_path", "notebookPath", "target_file", "targetFile", "file", "filename"} {
		if value, ok := input[key]; ok {
			if text, ok := value.(string); ok && strings.TrimSpace(text) != "" {
				paths = append(paths, filepath.FromSlash(strings.TrimSpace(text)))
			}
		}
	}
	patch, err := orchestratorPatchPaths(input)
	if err != nil {
		return nil, err
	}
	paths = append(paths, patch...)
	if len(paths) > orchestratorMaxScopeFiles {
		return nil, fmt.Errorf("tool call names more than %d files", orchestratorMaxScopeFiles)
	}
	return paths, nil
}

// orchestratorPatchPaths extracts the file names of a Codex apply_patch
// payload so the scope check can cover them.
func orchestratorPatchPaths(input map[string]any) ([]string, error) {
	text := ""
	for _, key := range []string{"command", "patch", "input", "text", "diff"} {
		if value, ok := input[key]; ok {
			if content, ok := value.(string); ok && strings.TrimSpace(content) != "" {
				text = content
				break
			}
		}
	}
	if text == "" {
		return nil, nil
	}
	if len(text) > 64<<10 {
		return nil, errors.New("patch payload is too large to verify")
	}
	paths := []string{}
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		for _, marker := range []string{"*** Update File: ", "*** Add File: ", "*** Delete File: ", "*** Move to: "} {
			if strings.HasPrefix(trimmed, marker) {
				target := strings.TrimSpace(strings.TrimPrefix(trimmed, marker))
				if target != "" {
					paths = append(paths, filepath.FromSlash(target))
				}
			}
		}
	}
	return paths, nil
}

func orchestratorRelativePath(project, target string) (string, bool) {
	trimmed := strings.TrimSpace(target)
	if trimmed == "" {
		return "", false
	}
	candidate := filepath.FromSlash(trimmed)
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(project, candidate)
	}
	relative, err := filepath.Rel(project, filepath.Clean(candidate))
	if err != nil {
		return "", false
	}
	relative = filepath.ToSlash(relative)
	if relative == "." || relative == ".." || strings.HasPrefix(relative, "../") {
		return "", false
	}
	return relative, true
}

func orchestratorNormalizeTool(name string) string {
	var builder strings.Builder
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			builder.WriteRune(r)
		}
	}
	return builder.String()
}

func parseCodexEvent(raw []byte) (codexEvent, error) {
	event := codexEvent{}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return event, errors.New("event payload is empty")
	}
	var payload map[string]any
	if err := json.Unmarshal(trimmed, &payload); err != nil {
		return event, errors.New("event payload is not a JSON object")
	}
	if payload == nil {
		return event, errors.New("event payload is not a JSON object")
	}
	name, ok := orchestratorEventField(payload, "hook_event_name", "hookEventName", "event_name", "eventName", "event")
	if !ok {
		return event, errors.New("event payload does not name an event")
	}
	event.name = name
	event.session, _ = orchestratorEventField(payload, "session_id", "sessionId", "session")
	event.tool, _ = orchestratorEventField(payload, "tool_name", "toolName", "tool")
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
	if event.input != nil {
		if event.model == "" {
			event.model, _ = orchestratorEventField(event.input, "model", "model_id", "modelId")
		}
		if event.effort == "" {
			event.effort, _ = orchestratorEventField(event.input, "reasoning_effort", "reasoningEffort", "effort")
		}
	}
	event.agentID, _ = orchestratorEventField(payload, "agent_id", "agentId", "subagent_id", "subagentId")
	if event.agentID == "" && event.input != nil {
		event.agentID, _ = orchestratorEventField(event.input, "agent_id", "agentId", "subagent_id", "subagentId")
	}
	nested := orchestratorNestedPayload(payload)
	event.exitCode, event.hasExitCode = orchestratorNumericField(payload, "exit_code", "exitCode", "status_code", "statusCode", "return_code", "returnCode")
	if !event.hasExitCode && nested != nil {
		event.exitCode, event.hasExitCode = orchestratorNumericField(nested, "exit_code", "exitCode", "status_code", "statusCode", "return_code", "returnCode")
	}
	event.failureCode, event.hasFailureCode = orchestratorNumericField(payload, "failure_code", "failureCode", "error_code", "errorCode")
	if !event.hasFailureCode && nested != nil {
		event.failureCode, event.hasFailureCode = orchestratorNumericField(nested, "failure_code", "failureCode", "error_code", "errorCode")
	}
	event.stopHookActive = orchestratorBooleanField(payload, "stop_hook_active", "stopHookActive")
	event.explicitStop = orchestratorBooleanField(payload, "explicit_stop", "explicitStop")
	if !event.explicitStop {
		reason, ok := orchestratorEventField(payload, "stop_reason", "stopReason", "reason")
		if ok {
			switch strings.ToLower(reason) {
			case "user", "user_request", "explicit", "manual", "cancelled", "canceled":
				event.explicitStop = true
			}
		}
	}
	event.fingerprint = orchestratorFingerprint(event)
	return event, nil
}

// orchestratorNestedPayload returns the structured tool result of an event.
// Raw string payloads are ignored so nothing unbounded is read.
func orchestratorNestedPayload(payload map[string]any) map[string]any {
	for _, key := range []string{"tool_response", "toolResponse", "tool_result", "toolResult", "result", "output"} {
		value, ok := payload[key]
		if !ok {
			continue
		}
		if object, ok := value.(map[string]any); ok {
			return object
		}
	}
	return nil
}

// orchestratorNumericField reads a nonnegative integer field only.
func orchestratorNumericField(payload map[string]any, names ...string) (int64, bool) {
	for _, name := range names {
		value, ok := payload[name]
		if !ok {
			continue
		}
		number, ok := value.(float64)
		if !ok || number < 0 || number != math.Trunc(number) {
			continue
		}
		return int64(number), true
	}
	return 0, false
}

func orchestratorBooleanField(payload map[string]any, names ...string) bool {
	for _, name := range names {
		value, ok := payload[name]
		if !ok {
			continue
		}
		if flag, ok := value.(bool); ok {
			return flag
		}
	}
	return false
}

// orchestratorFingerprint identifies one tool call so a replayed approval
// cannot be granted twice. It stores a digest, never the payload.
func orchestratorFingerprint(event codexEvent) string {
	payload := ""
	if event.input != nil {
		if encoded, err := json.Marshal(event.input); err == nil {
			payload = string(encoded)
		}
	}
	sum := sha256.Sum256([]byte(event.session + "\x00" + event.tool + "\x00" + payload))
	return hex.EncodeToString(sum[:])
}

func orchestratorEventField(payload map[string]any, names ...string) (string, bool) {
	for _, name := range names {
		value, ok := payload[name]
		if !ok {
			continue
		}
		if text, ok := value.(string); ok && strings.TrimSpace(text) != "" {
			return strings.TrimSpace(text), true
		}
	}
	return "", false
}

func appendOrchestratorReceipt(receipts []OrchestratorReceipt, receipt OrchestratorReceipt) []OrchestratorReceipt {
	receipts = append(receipts, receipt)
	if len(receipts) > orchestratorMaxReceipts {
		receipts = receipts[len(receipts)-orchestratorMaxReceipts:]
	}
	return receipts
}

// writeOrchestratorTelemetry writes one bounded local record for the action.
// The record never leaves the machine and never blocks the command.
func writeOrchestratorTelemetry(env OrchestratorEnv, action string, observations *orchestratorObservations, result any, err error, elapsed time.Duration) {
	home, homeErr := orchestratorHome(env)
	if homeErr != nil {
		return
	}
	if !learning.OrchestratorTelemetryEnabled(home) {
		return
	}
	record := orchestratorTelemetryRecord(action, observations, result, err, home, elapsed)
	_ = learning.AppendOrchestratorRecord(home, record)
}

// orchestratorTelemetryRecord maps one action to the fixed record schema.
func orchestratorTelemetryRecord(action string, observations *orchestratorObservations, result any, err error, home string, elapsed time.Duration) learning.OrchestratorRecord {
	record := learning.OrchestratorRecord{Action: action, Elapsed: elapsed, Status: "ok", Outcome: "ok"}
	if err != nil {
		record.Status = "error"
		record.Outcome = "failed"
		// A failed action records no raw input identifier.
		record.RouteKind = ""
		record.RequestedWorker = ""
		record.RequestedAdapter = ""
		record.RequestedModel = ""
		record.RequestedEffort = ""
	}
	if observations == nil {
		return record
	}
	record.ProjectScope = orchestratorScopeID(home, "project", "", observations.Project)
	record.TaskScope = orchestratorScopeID(home, "task", observations.Project, observations.Task)
	record.SessionScope = orchestratorScopeID(home, "session", observations.Project, observations.Session)
	record.PolicyDigest = observations.PolicyDigest
	record.RouteKind = observations.RequestedKind
	record.RequestedWorker = observations.RequestedWorker
	record.RequestedAdapter = observations.RequestedAdapter
	record.HookEvent = observations.HookEvent
	switch value := result.(type) {
	case OrchestratorRouteResult:
		// A lead is a recommendation, never an actual assignment.
		record.RecommendedLeadModel = value.Lead.Model
		record.RecommendedLeadEffort = value.Lead.Effort
		if value.Worker != nil {
			record.RequestedModel = value.Worker.Model
			record.RequestedEffort = value.Worker.Effort
		}
	case OrchestratorLifecycleResult:
		record.Outcome = value.Status
		record.Verified = value.Verified
		record.ScopeCount = len(value.Scope)
		if value.LearningCandidate != "" {
			record.LearningStatus = "staged_inactive"
		}
	case OrchestratorHookResult:
		record.GuardDecision = value.Decision
		record.ReasonCode = orchestratorReasonCode(value.Reason)
		if value.Decision != "" {
			record.Outcome = value.Decision
		}
	}
	if observations.State != nil {
		record.Failures = observations.State.TotalFailures
		record.AmbiguousFailures = observations.State.AmbiguousFailures
		record.Rework = observations.State.SameCauseFailures
	}
	if observations.Metrics != nil {
		if observations.Metrics.ActualModel != "" {
			record.ActualModel = observations.Metrics.ActualModel
		}
		if observations.Metrics.ActualEffort != "" {
			record.ActualEffort = observations.Metrics.ActualEffort
		}
		record.SessionReused = observations.Metrics.SessionReused
		record.InputTokens = observations.Metrics.InputTokens
		record.CachedInputTokens = observations.Metrics.CachedInputTokens
		record.OutputTokens = observations.Metrics.OutputTokens
		record.BilledUSD = observations.Metrics.BilledUSD
		record.EstimatedUSD = observations.Metrics.EstimatedUSD
	}
	return record
}

// orchestratorScopeID returns a pseudonymous identifier scoped to the private
// home. It never exposes the project, task or session value.
func orchestratorScopeID(home, kind, project, value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(home + "\x00" + kind + "\x00" + project + "\x00" + trimmed))
	return hex.EncodeToString(sum[:6])
}

// orchestratorReasonCode maps a guard reason to a fixed, bounded code.
func orchestratorReasonCode(reason string) string {
	switch {
	case reason == "":
		return "none"
	case strings.HasPrefix(reason, "malformed event"):
		return "malformed_event"
	case strings.HasPrefix(reason, "unsupported event"):
		return "unsupported_event"
	case reason == "task is missing":
		return "task_missing"
	case strings.HasPrefix(reason, "task is "):
		return "task_not_active"
	case reason == "task state cannot be validated":
		return "state_invalid"
	case reason == "task is not bound to a project":
		return "project_unbound"
	case strings.HasPrefix(reason, "event session"):
		return "session_mismatch"
	case reason == "duplicate or replayed tool call":
		return "duplicate_call"
	case reason == "a worker with this model is already running":
		return "duplicate_worker"
	case reason == "worker budget is exhausted":
		return "worker_budget"
	case strings.HasPrefix(reason, "spawn "):
		return "spawn_not_allowed"
	case strings.HasPrefix(reason, "edit target"):
		return "edit_scope"
	case reason == "edit tool does not name a file":
		return "edit_malformed"
	case strings.HasPrefix(reason, "a read-only assignment"):
		return "read_only"
	case reason == "routing policy validation failed":
		return "policy_invalid"
	case reason == "the task scope is invalid":
		return "scope_invalid"
	case reason == "guard state is unavailable":
		return "guard_unavailable"
	case strings.HasPrefix(reason, "tool call names more than"):
		return "too_many_files"
	case strings.HasPrefix(reason, "patch payload is too large"):
		return "patch_too_large"
	case strings.HasPrefix(reason, "an edit outside the declared scope"):
		return "out_of_scope_edit"
	default:
		return "unspecified"
	}
}
