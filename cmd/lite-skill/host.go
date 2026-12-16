package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/stancsz/lite-skill/internal/host"
)

func hostCommand(args []string, output, diagnostics io.Writer, input io.Reader) error {
	if len(args) == 0 {
		return usageError()
	}
	switch args[0] {
	case "evidence":
		if len(args) != 4 || args[1] != "show" {
			return errors.New("usage: evidence show PATH ID")
		}
		v, err := host.ShowEvidence(args[2], args[3])
		if err != nil {
			return err
		}
		return printJSON(output, map[string]string{"id": args[3], "lines": v})
	case "check":
		if len(args) < 2 {
			return usageError()
		}
		options, err := parseOptions(args[2:])
		if err != nil {
			return err
		}
		if err := validateOptions(options, "action"); err != nil {
			return err
		}
		action := options["action"]
		if action == "" {
			return errors.New("check requires --action inspect|preflight|complete")
		}
		result, err := host.Check(args[1], action)
		if err != nil {
			return err
		}
		return printJSON(output, result)
	case "route":
		options, err := parseOptions(args[1:])
		if err != nil {
			return err
		}
		if err := validateOptions(options, "scope"); err != nil {
			return err
		}
		if options["scope"] == "" {
			return errors.New("route requires --scope inspect|go|execute")
		}
		result, err := host.SuggestRoute(options["scope"])
		if err != nil {
			return err
		}
		return printJSON(output, result)
	case "context":
		if len(args) < 3 || args[1] != "refresh" {
			return usageError()
		}
		options, err := parseOptions(args[3:])
		if err != nil {
			return err
		}
		if err := validateOptions(options, "cache"); err != nil {
			return err
		}
		result, err := host.RefreshContext(args[2], options["cache"])
		if err != nil {
			return err
		}
		return printJSON(output, result)
	case "checkpoint", "resume":
		if len(args) < 2 {
			return usageError()
		}
		options, err := parseOptions(args[2:])
		if err != nil {
			return err
		}
		if err := validateOptions(options, "id", "cache"); err != nil {
			return err
		}
		if options["id"] == "" {
			return fmt.Errorf("%s requires --id", args[0])
		}
		if args[0] == "checkpoint" {
			result, err := host.SaveCheckpoint(args[1], options["cache"], options["id"])
			if err != nil {
				return err
			}
			return printJSON(output, result)
		}
		result, err := host.ResumeCheckpoint(args[1], options["cache"], options["id"])
		if err != nil {
			return err
		}
		return printJSON(output, result)
	case "orchestrate":
		if len(args) != 3 {
			return errors.New("usage: lite-skill orchestrate ROOT ACTION")
		}
		return orchestrateCommand(args[1:], output, diagnostics, input)
	case "mcp":
		options, err := parseOptions(args[1:])
		if err != nil {
			return err
		}
		if err := validateOptions(options, "root"); err != nil {
			return err
		}
		if options["root"] == "" {
			return errors.New("mcp requires an explicit --root PATH")
		}
		return host.ServeMCP(options["root"], input, output)
	default:
		return usageError()
	}
}

func parseOptions(args []string) (map[string]string, error) {
	options := map[string]string{}
	for index := 0; index < len(args); index++ {
		arg := args[index]
		if len(arg) < 3 || arg[:2] != "--" {
			return nil, fmt.Errorf("unexpected argument %q", arg)
		}
		key := arg[2:]
		if _, exists := options[key]; exists {
			return nil, fmt.Errorf("duplicate option --%s", key)
		}
		if index+1 >= len(args) || len(args[index+1]) >= 2 && args[index+1][:2] == "--" {
			return nil, fmt.Errorf("option --%s requires a value", key)
		}
		options[key] = args[index+1]
		index++
	}
	return options, nil
}

func validateOptions(options map[string]string, allowed ...string) error {
	allowedSet := make(map[string]struct{}, len(allowed))
	for _, key := range allowed {
		allowedSet[key] = struct{}{}
	}
	for key := range options {
		if _, ok := allowedSet[key]; !ok {
			return fmt.Errorf("unknown option --%s", key)
		}
	}
	return nil
}

func printJSON(output io.Writer, value any) error {
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

func usageError() error {
	return errors.New("usage: lite-skill check PATH --action inspect|preflight|complete | route --scope inspect|go|execute | context refresh PATH [--cache ABS_PATH] | checkpoint PATH --id ID [--cache ABS_PATH] | resume PATH --id ID [--cache ABS_PATH] | mcp --root PATH | orchestrate ROOT ACTION")
}
