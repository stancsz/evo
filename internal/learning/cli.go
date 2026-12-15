package learning

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Main dispatches the learning protocol commands. A host should register its trusted checks before calling it.
func Main(args []string) error {
	if len(args) == 0 {
		return errors.New("expected run, memory, wiki, telemetry, cost, or materialize")
	}
	switch args[0] {
	case "sbfs":
		return sbfs(args[1:])
	case "run":
		return runCommand(args[1:])
	case "memory":
		if len(args) > 1 && args[1] == "recall" {
			return wikiCommand(append([]string{"list"}, args[2:]...))
		}
		if len(args) > 1 && args[1] == "collect" {
			return runCommand(args[2:])
		}
		return settingCommand(args[1:], "learning_enabled")
	case "telemetry":
		if len(args) > 1 && (args[1] == "report" || args[1] == "export" || args[1] == "purge") {
			return telemetryCommand(args[1:])
		}
		return settingCommand(args[1:], "telemetry_enabled")
	case "wiki":
		if len(args) > 1 && args[1] == "export" {
			return exportWiki(args[2:])
		}
		return wikiCommand(args[1:])
	case "cost":
		return costCommand(args[1:])
	case "materialize":
		return materializeCommand(args[1:])
	default:
		return fmt.Errorf("unknown learning command %q", args[0])
	}
}

func runCommand(args []string) error {
	for _, arg := range args {
		if arg == "--skill-dir" || strings.HasPrefix(arg, "--skill-dir=") {
			return runSkillDirCommand(args)
		}
	}
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	skill := fs.String("skill", "", "skill ID")
	version := fs.String("version", "", "skill version")
	trigger := fs.String("trigger", "", "trigger code")
	checkID := fs.String("check", "", "registered trusted check ID")
	cases := fs.String("cases", "", "author-supplied regression cases")
	candidatePath := fs.String("candidate", "", "caller-supplied OKF Recovery Markdown candidate")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("unexpected run arguments")
	}
	if *skill == "" || *version == "" || *trigger == "" || *checkID == "" {
		return errors.New("run requires --skill, --version, --trigger, and --check")
	}
	var check CheckFunc
	var err error
	if *checkID == "cases" {
		tests, key, e := readCases(*cases)
		if e != nil {
			return e
		}
		check = caseVerifier(tests)
		*checkID = key
	} else {
		if *cases != "" {
			return errors.New("--cases requires --check cases")
		}
		check, err = resolveCheck(*checkID)
	}
	if err != nil {
		return err
	}
	request := RunRequest{Scope: Scope{SkillID: *skill, Version: *version, Trigger: *trigger}, CheckID: *checkID}
	if *candidatePath != "" {
		data, err := readRegularFile(*candidatePath, maxLessonBytes)
		if err != nil {
			return err
		}
		request.Candidate = &Candidate{Markdown: string(data)}
	}
	store, err := openDefault()
	if err != nil {
		return err
	}
	defer store.Close()
	result, runErr := Run(context.Background(), store, request, check)
	encoded, _ := json.Marshal(result)
	fmt.Println(string(encoded))
	if runErr == nil && result.CandidateRejected {
		return errors.New("candidate failed verification")
	}
	return runErr
}

func settingCommand(args []string, key string) error {
	if len(args) != 1 {
		return errors.New("expected enable, disable, or status")
	}
	store, err := openDefault()
	if err != nil {
		return err
	}
	defer store.Close()
	if args[0] == "status" {
		var enabled bool
		if key == "learning_enabled" {
			enabled, err = store.LearningEnabled(context.Background())
		} else {
			enabled, err = store.TelemetryEnabled(context.Background())
		}
		if err == nil {
			fmt.Printf("%s=%t\n", key, enabled)
		}
		return err
	}
	if args[0] != "enable" && args[0] != "disable" {
		return errors.New("expected enable, disable, or status")
	}
	enabled := args[0] == "enable"
	if err := store.SetEnabled(context.Background(), key, enabled); err != nil {
		return err
	}
	fmt.Printf("%s=%t\n", key, enabled)
	return nil
}

func wikiCommand(args []string) error {
	if len(args) == 0 {
		return errors.New("expected list or show")
	}
	fs := flag.NewFlagSet("wiki", flag.ContinueOnError)
	skill := fs.String("skill", "", "skill ID")
	version := fs.String("version", "", "skill version")
	trigger := fs.String("trigger", "", "trigger code")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *skill == "" || *version == "" || *trigger == "" {
		return errors.New("wiki commands require --skill, --version, and --trigger")
	}
	scope := Scope{SkillID: *skill, Version: *version, Trigger: *trigger}
	if err := validScope(scope); err != nil {
		return err
	}
	store, err := openDefault()
	if err != nil {
		return err
	}
	defer store.Close()
	lessons, err := store.Lessons(context.Background(), scope)
	if err != nil {
		return err
	}
	switch args[0] {
	case "list":
		if len(lessons) > 5 {
			lessons = lessons[:5]
		}
		for _, lesson := range lessons {
			fmt.Printf("%s\t%s\t%s\n", lesson.ID, lesson.EvidenceID, lesson.CreatedAt.Format(time.RFC3339))
		}
		return nil
	case "show":
		if fs.NArg() != 1 {
			return errors.New("wiki show requires one lesson ID")
		}
		for _, lesson := range lessons {
			if lesson.ID == fs.Arg(0) {
				fmt.Print(lesson.Markdown)
				return nil
			}
		}
		return errors.New("verified lesson not found in requested scope")
	default:
		return errors.New("expected list or show")
	}
}

func costCommand(args []string) error {
	if len(args) != 0 {
		return errors.New("cost takes no arguments")
	}
	store, err := openDefault()
	if err != nil {
		return err
	}
	defer store.Close()
	metrics, err := store.Metrics(context.Background())
	if err != nil {
		return err
	}
	var elapsed int64
	var lessonHits, checks, promoted int
	for _, item := range metrics {
		elapsed += item.Elapsed.Milliseconds()
		lessonHits += item.LessonsUsed
		checks += item.Checks
		promoted += item.Promoted
	}
	fmt.Printf("observed_iterations=%d elapsed_ms=%d lessons_used=%d verification_checks=%d candidates_promoted=%d; no savings inferred\n", len(metrics), elapsed, lessonHits, checks, promoted)
	return nil
}

func openDefault() (*SQLiteStore, error) {
	home, err := StateHome()
	if err != nil {
		return nil, err
	}
	return Open(home)
}

func StateHome() (string, error) {
	home := os.Getenv("LITE_SKILL_HOME")
	if home == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		home = filepath.Join(base, "lite-skill")
	}
	return home, nil
}
