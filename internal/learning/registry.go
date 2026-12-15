package learning

import (
	"errors"
	"regexp"
	"sync"
)

var checkIDPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._-]{0,63}$`)
var registry = struct {
	sync.RWMutex
	checks map[string]CheckFunc
}{checks: map[string]CheckFunc{}}

// RegisterCheck adds executable verification owned by the host integration. Wiki text never registers code.
func RegisterCheck(id string, check CheckFunc) error {
	if !checkIDPattern.MatchString(id) || check == nil {
		return errors.New("check ID and implementation are required")
	}
	registry.Lock()
	defer registry.Unlock()
	if _, exists := registry.checks[id]; exists {
		return errors.New("trusted check already registered")
	}
	registry.checks[id] = check
	return nil
}
func resolveCheck(id string) (CheckFunc, error) {
	registry.RLock()
	check := registry.checks[id]
	registry.RUnlock()
	if check == nil {
		return nil, ErrCheckUnavailable
	}
	return check, nil
}
