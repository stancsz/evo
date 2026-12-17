package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/stancsz/lite-skill/internal/audit"
	"github.com/stancsz/lite-skill/internal/episodes"
	"github.com/stancsz/lite-skill/internal/host"
	"github.com/stancsz/lite-skill/internal/learning"
	"github.com/stancsz/lite-skill/internal/search"
	"github.com/stancsz/lite-skill/internal/transfer"
)

type profileResult struct {
	EntryBytes           int    `json:"entry_bytes"`
	DuplicateReferences  int    `json:"duplicate_references"`
	DeferredBytes        int64  `json:"deferred_bytes"`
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

type countedOutput struct {
	io.Writer
	size      int64
	retrieval *learning.RetrievalStats
}

func (o *countedOutput) Write(data []byte) (int, error) {
	n, e := o.Writer.Write(data)
	o.size += int64(n)
	return n, e
}

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "collect" || os.Args[1] == "student" || os.Args[1] == "dataset" || os.Args[1] == "cora") {
		if err := episodes.Run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	started := time.Now()
	output := &countedOutput{Writer: os.Stdout}
	code := run(os.Args[1:], output, os.Stderr)
	if len(os.Args) > 1 && os.Args[1] != "doctor" && os.Args[1] != "recovery" && os.Args[1] != "learn" && os.Args[1] != "transfer-observe" {
		size := output.size
		if size == 0 {
			size = -1
		}
		op := os.Args[1]
		if op == "run" && len(os.Args) > 2 && !strings.HasPrefix(os.Args[2], "-") {
			op = "workflow"
		}
		learning.RecordCommand(op, code, started, size, output.retrieval)
	}
	os.Exit(code)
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
	if args[0] == "install" || args[0] == "lock" || (args[0] == "run" && len(args) > 1 && !strings.HasPrefix(args[1], "-")) {
		if err := packageCommand(args, stdout); err != nil {
			return fail(stderr, err.Error())
		}
		return 0
	}
	switch args[0] {
	case "doctor", "recovery":
		if args[0] == "doctor" && len(args) > 1 && args[1] != "--json" {
			return skillCommand(args, stdout, stderr)
		}
		if err := transfer.Health(args, os.Stdin, stdout, func(root string) error {
			for _, a := range []string{"preflight", "complete"} {
				if _, e := host.Check(root, a); e != nil {
					return e
				}
			}
			return nil
		}); err != nil {
			return fail(stderr, err.Error())
		}
		return 0
	case "learn", "teach", "practice":
		a := args[0]
		if a == "learn" && len(args) == 4 && args[1] == "simulate" && args[2] == "--suite" && args[3] == "all" {
			a = "simulate-all"
		} else if a == "learn" {
			if len(args) != 2 {
				return fail(stderr, "usage: lite-skill learn ACTION")
			}
			a = args[1]
		} else if len(args) != 1 {
			return fail(stderr, "expected JSON stdin")
		}
		if err := transfer.Workflow(a, os.Stdin, stdout); err != nil {
			return fail(stderr, err.Error())
		}
		return 0
	case "transfer-observe":
		if err := transfer.Observe(os.Stdin, stdout); err != nil {
			return fail(stderr, err.Error())
		}
		return 0
	case "active", "grade", "stuck", "hint", "share", "shared", "dismiss", "capture", "inbox", "distill", "reproduce", "evaluate", "qualify", "capabilities", "recall", "feedback", "regress", "suspend":
		if len(args) != 1 {
			return fail(stderr, "transfer actions read one JSON request on stdin")
		}
		if err := transfer.Command(args[0], os.Stdin, stdout); err != nil {
			return fail(stderr, err.Error())
		}
		return 0
	case "ask", "show", "index":
		if err := retrievalCommand(args, stdout); err != nil {
			return fail(stderr, err.Error())
		}
		return 0
	case "check", "route", "context", "checkpoint", "resume", "evidence", "mcp", "orchestrate":
		if err := hostCommand(args, stdout, stderr, os.Stdin); err != nil {
			return fail(stderr, err.Error())
		}
		return 0
	case "search":
		if err := search.Main(args[1:]); err != nil {
			return fail(stderr, err.Error())
		}
		return 0
	case "sbfs", "run", "memory", "wiki", "telemetry", "cost", "materialize":
		if err := learning.RegisterBuiltins(); err != nil {
			return fail(stderr, err.Error())
		}
		if err := learning.Main(args); err != nil {
			return fail(stderr, err.Error())
		}
		return 0
	case "init", "validate", "inspect", "list", "optimize":
		return skillCommand(args, stdout, stderr)
	}
	var result any
	switch args[0] {
	case "audit":
		if len(args) != 2 && (len(args) != 3 || args[2] != "--full") {
			return fail(stderr, "usage: lite-skill audit PATH [--full]")
		}
		snapshot, err := audit.Scan(args[1], nil)
		if err != nil {
			return fail(stderr, err.Error())
		}
		if len(args) == 2 && (len(snapshot.Report.Files) > 8 || len(snapshot.Report.References) > 12) {
			result = map[string]any{"indexed_files": len(snapshot.Report.Files), "indexed_bytes": snapshot.Report.TotalBytes, "references": len(snapshot.Report.References), "repeated_targets": len(snapshot.Report.Repeated), "unindexed": "unknown", "details": "audit PATH --full"}
		} else {
			result = snapshot.Report
		}
	case "profile":
		if len(args) != 2 {
			return fail(stderr, "usage: lite-skill profile PATH")
		}
		snapshot, err := audit.Scan(args[1], nil)
		if err != nil {
			return fail(stderr, err.Error())
		}
		entry := len(snapshot.Contents["SKILL.md"])
		duplicates := 0
		for _, r := range snapshot.Report.Repeated {
			duplicates += len(r.Occurrences) - 1
		}
		result = profileResult{EntryBytes: entry, DeferredBytes: snapshot.Report.TotalBytes - int64(entry), DuplicateReferences: duplicates, Command: "profile", IndexedFiles: len(snapshot.Report.Files), IndexedBytes: snapshot.Report.TotalBytes, ReferenceOccurrences: len(snapshot.Report.References), EstimatedTokens: (snapshot.Report.TotalBytes + 3) / 4, EstimateBasis: "UTF-8 bytes divided by 4, rounded up; heuristic, not a model-token count or savings estimate"}
	case "compile":
		if len(args) != 4 || args[2] != "--out" || strings.TrimSpace(args[3]) == "" {
			return fail(stderr, "usage: lite-skill compile PATH --out NEW")
		}
		// Compiling a runnable package must retain the manifest, gates and
		// named ranges, including files with no Markdown link.
		if _, err := os.Lstat(filepath.Join(args[1], "lite-skill.yaml")); !os.IsNotExist(err) {
			if err := packageCommand(args, stdout); err != nil {
				return fail(stderr, err.Error())
			}
			return 0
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

On-demand retrieval:
  index PATH                 Refresh local instruction and reference index
  ask PATH "query"           Top entries, optionally --skill ID --version V --trigger CODE
  show PATH ID [--offset N]  Expand a result with the same scope flags

Index and verification:
  audit PATH [--full]
  profile PATH
  compile PATH --out NEW
  benchmark --baseline PATH --candidate PATH
  search --root PATH --scope skill|project|wiki --query TERMS

Workflow:
  install PATH --out NEW_DIRECTORY
  lock PATH --reviewed
  run PATH [--evidence ID | --query TERMS [--skill ID --version V --trigger CODE]]
  check PATH --action inspect|preflight|complete
  route --scope inspect|go|execute
  context refresh PATH --cache DIR
  checkpoint|resume PATH --cache DIR --id ID
  evidence show PATH ID
  mcp --root PATH

Orchestration (optional codex-orchestrator kernel):
  doctor [--json] | recovery plan|preview|apply|verify ID
  learn compare|assess|calibrate|profile|support|drill|simulate [--suite all]
  teach | practice | learn ACTION   JSON stdin, learn simulate needs no input
  learn materials|notes|rehearse|mastery|exam|consult|impact   Host open-book ledger
  active|grade|stuck|hint|share|shared|dismiss|capture|inbox|distill|reproduce|evaluate|qualify|capabilities|recall|feedback|regress|suspend  JSON stdin (docs/transfer.md)
  orchestrate ROOT ACTION   route|begin|pause|resume|fail|finish|status|hook
                                observe|reconcile|report|learn|evaluate
                                JSON on stdin, one JSON object on stdout

Learning:
  sbfs recall|export --root PATH --skill ID --version V --trigger CODE
  materialize --skill ID --version V --trigger CODE --check cases --cases FILE --lesson ID
              --source PATH --out NEW --next-version V2
  run --skill-dir PATH [--cases FILE] [--stdin]
  run --skill ID --version V --trigger CODE --check cases --cases FILE [--candidate NOTE]
  memory enable|disable|status|collect|recall
  wiki list|show --skill ID --version V --trigger CODE [LESSON_ID]
  collect enable|disable|doctor|status|report|retain DAYS|purge --confirm
  student status [EPISODE]|record   (lead JSON stdin)
  cora status | query [ABSOLUTE_BUNDLE] | export ABSOLUTE_NEW_JSONL   (JSON stdin for query and export)
  dataset stats|validate|export ABSOLUTE_NEW_DIRECTORY
  telemetry enable|disable|status|report|purge --confirm
  telemetry export --out NEW | --otlp http/protobuf|grpc
  wiki export --skill ID --version V --trigger CODE --out NEW
  cost

All filesystem commands require explicit local paths. Public web search is opt-in;
CDP requires an explicit dedicated loopback browser. Optimize is opt-in and rejects ambiguous cuts.
`
