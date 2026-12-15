package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/stancsz/lite-skill/internal/audit"
	"github.com/stancsz/lite-skill/internal/learning"
	"github.com/stancsz/lite-skill/internal/search"
)

type profileResult struct {
	Command              string `json:"command"`
	IndexedFiles         int    `json:"indexed_files"`
	IndexedBytes         int64  `json:"indexed_bytes"`
	ReferenceOccurrences int    `json:"reference_occurrences"`
	EstimatedTokens      int64  `json:"estimated_tokens"`
	EstimateBasis        string `json:"estimate_basis"`
}

type compileResult struct {
	Command string `json:"command"`
	Output  string `json:"output"`
	Files   int    `json:"files"`
	Bytes   int64  `json:"bytes"`
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stdout, helpText)
		return 0
	}
	if args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprint(stdout, helpText)
		return 0
	}
	switch args[0] {
	case "check", "route", "context", "checkpoint", "resume", "evidence", "mcp":
		if err := hostCommand(args, stdout, stderr, os.Stdin); err != nil {
			return fail(stderr, err.Error())
		}
		return 0
	case "search":
		if err := search.Main(args[1:]); err != nil {
			return fail(stderr, err.Error())
		}
		return 0
	case "run", "memory", "wiki", "telemetry", "cost", "materialize":
		if err := learning.RegisterBuiltins(); err != nil {
			return fail(stderr, err.Error())
		}
		if err := learning.Main(args); err != nil {
			return fail(stderr, err.Error())
		}
		return 0
	case "init", "validate", "inspect", "doctor", "list", "optimize":
		return skillCommand(args, stdout, stderr)
	}
	var result any
	switch args[0] {
	case "audit":
		if len(args) != 2 {
			return fail(stderr, "usage: lite-skill audit PATH")
		}
		snapshot, err := audit.Scan(args[1], nil)
		if err != nil {
			return fail(stderr, err.Error())
		}
		result = snapshot.Report
	case "profile":
		if len(args) != 2 {
			return fail(stderr, "usage: lite-skill profile PATH")
		}
		snapshot, err := audit.Scan(args[1], nil)
		if err != nil {
			return fail(stderr, err.Error())
		}
		result = profileResult{Command: "profile", IndexedFiles: len(snapshot.Report.Files), IndexedBytes: snapshot.Report.TotalBytes, ReferenceOccurrences: len(snapshot.Report.References), EstimatedTokens: (snapshot.Report.TotalBytes + 3) / 4, EstimateBasis: "UTF-8 bytes divided by 4, rounded up; heuristic, not a model-token count or savings estimate"}
	case "compile":
		if len(args) != 4 || args[2] != "--out" || strings.TrimSpace(args[3]) == "" {
			return fail(stderr, "usage: lite-skill compile PATH --out NEW")
		}
		compiled, err := audit.Compile(args[1], args[3], nil)
		if err != nil {
			return fail(stderr, err.Error())
		}
		result = compileResult{Command: "compile", Output: compiled.Output, Files: compiled.Files, Bytes: compiled.Bytes}
	case "benchmark":
		if len(args) != 5 || args[1] != "--baseline" || args[3] != "--candidate" {
			return fail(stderr, "usage: lite-skill benchmark --baseline PATH --candidate PATH")
		}
		comparison, err := audit.Compare(args[2], args[4], nil)
		if err != nil {
			return fail(stderr, err.Error())
		}
		result = comparison
	default:
		return fail(stderr, "unknown command: "+args[0])
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(result); err != nil {
		return fail(stderr, err.Error())
	}
	return 0
}

func fail(stderr io.Writer, message string) int {
	fmt.Fprintf(stderr, "lite-skill: %s\n", message)
	return 2
}

const helpText = `Lite Skill - AI Agent Skill Runtime

Usage: lite-skill <command> [arguments]

Skill lifecycle:
  init PATH                 Create a starter skill (refuses existing paths)
  validate PATH             Check frontmatter and indexed Markdown links
  inspect PATH              Show skill metadata and indexed file sizes/hashes
  doctor PATH               Run local, read-only skill checks
  list DIRECTORY            List direct child skill folders
  optimize PATH --out NEW   Extract only explicit ## Optional: sections

Index and verification:
  audit PATH
  profile PATH
  compile PATH --out NEW
  benchmark --baseline PATH --candidate PATH
  search --root PATH --scope skill|project|wiki --query TERMS

Workflow:
  check PATH --action inspect|preflight|complete
  route --scope inspect|go|execute
  context refresh PATH --cache DIR
  checkpoint|resume PATH --cache DIR --id ID
  evidence show PATH ID
  mcp --root PATH

Learning:
  materialize --skill ID --version V --trigger CODE --check fixture --lesson ID
              --source PATH --out NEW --next-version V2
  run --skill-dir PATH
  run --skill ID --version V --trigger CODE --check REGISTERED_ID [--candidate PATH]
  memory enable|disable|status
  wiki list|show --skill ID --version V --trigger CODE [LESSON_ID]
  telemetry enable|disable|status
  cost
  materialize (not implemented by the current learning package)

All filesystem commands require explicit local paths. Public web search is opt-in;
browser-backed search is disabled. Optimize is opt-in and rejects ambiguous cuts.
`
