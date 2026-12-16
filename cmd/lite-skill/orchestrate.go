package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/stancsz/lite-skill/internal/host"
)

const orchestrateInputLimit = 1 << 20

// orchestrateCommand runs one orchestrate action. The skill folder is the
// first argument, the action the second, and one JSON object arrives on
// standard input. One JSON object leaves on standard output.
func orchestrateCommand(args []string, output, diagnostics io.Writer, input io.Reader) error {
	if len(args) != 2 {
		return errors.New("usage: lite-skill orchestrate ROOT ACTION")
	}
	root, action := strings.TrimSpace(args[0]), strings.TrimSpace(args[1])
	if root == "" || action == "" {
		return errors.New("usage: lite-skill orchestrate ROOT ACTION")
	}
	raw, err := io.ReadAll(io.LimitReader(input, orchestrateInputLimit+1))
	if err != nil {
		return fmt.Errorf("read input: %w", err)
	}
	if len(raw) > orchestrateInputLimit {
		return errors.New("input exceeds the 1 MiB limit")
	}
	env := host.OrchestratorEnv{
		Task:    os.Getenv("CODEX_ORCHESTRATOR_TASK"),
		Project: os.Getenv("CODEX_ORCHESTRATOR_PROJECT"),
	}
	switch action {
	case "observe":
		// The observer never fails the host: the hook always sees an empty
		// object and the telemetry never blocks a turn.
		_ = host.OrchestrateObserve(orchestrateRoot(root, action, env), raw, env)
		return printJSON(output, map[string]any{})
	case "reconcile", "report", "learn", "evaluate":
		result, err := host.OrchestrateTelemetry(action, orchestrateRoot(root, action, env), raw, env)
		if err != nil {
			return err
		}
		return printJSON(output, result)
	}
	result, err := host.Orchestrate(orchestrateRoot(root, action, env), action, raw, env)
	if err != nil {
		return err
	}
	return printJSON(output, result)
}

// orchestrateRoot resolves the skill folder. A relative hook root resolves
// against the bound project so the project hook command can stay short.
func orchestrateRoot(root, action string, env host.OrchestratorEnv) string {
	if filepath.IsAbs(root) {
		return filepath.Clean(root)
	}
	base := ""
	if action == "hook" {
		base = env.Project
	}
	if base == "" || !filepath.IsAbs(base) {
		if working, err := os.Getwd(); err == nil {
			base = working
		}
	}
	if base == "" {
		return root
	}
	return filepath.Join(base, root)
}
