package host

import (
	"fmt"
)

type RouteSuggestion struct {
	Scope           string `json:"scope"`
	SuggestedRole   string `json:"suggested_role"`
	ActualExecution string `json:"actual_execution"`
}

func SuggestRoute(scope string) (RouteSuggestion, error) {
	result := RouteSuggestion{Scope: scope, ActualExecution: "Offload required; this runtime never executes work"}
	switch scope {
	case "inspect":
		result.SuggestedRole = "explorer (read-only inspection)"
	case "go":
		result.SuggestedRole = "Go specialist (recommendation only; dispatch implementation through Offload)"
	case "execute":
		result.SuggestedRole = "Offload (mandatory for actual execution)"
	default:
		return RouteSuggestion{}, fmt.Errorf("unknown explicit scope %q; use inspect, go, or execute", scope)
	}
	return result, nil
}
