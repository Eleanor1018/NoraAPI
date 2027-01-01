package scheduler

import "github.com/Eleanor1018/NoraAPI/internal/account"

// Capability is a requirement on the selected registration, independent of
// the route's protocol and authorization. Zero leaves ordinary routing intact.
type Capability uint8

const (
	ClaudeSDK Capability = iota + 1
	AntigravityMCP
)

func (w *Worker) supports(c Capability) bool {
	if c == 0 {
		return true
	}
	if w.Kind != Runner || w.AuthMode != account.Subscription {
		return false
	}
	switch c {
	case ClaudeSDK:
		return w.Provider == "claude" && w.ClaudeSDK
	case AntigravityMCP:
		return w.Provider == "antigravity" && w.AntigravityMCP
	}
	return false
}

// Supports checks the published inventory before the gateway spends key
// budget. Availability may change and is evaluated while leasing.
func (p *Pool) Supports(seat, model string, c Capability) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, w := range p.routes[route{seat, model}] {
		if w.supports(c) {
			return true
		}
	}
	return false
}
