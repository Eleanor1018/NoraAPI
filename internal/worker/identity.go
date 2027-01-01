package worker

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"slices"

	"github.com/Eleanor1018/NoraAPI/internal/account"
)

type Identity struct {
	AntigravityMCP bool     `json:"antigravity_mcp,omitempty"`
	ClaudeSDK      bool     `json:"claude_sdk,omitempty"`
	AuthMode       string   `json:"auth_mode,omitempty"`
	Provider       string   `json:"provider,omitempty"`
	ID             string   `json:"id"`
	Seat           string   `json:"seat"`
	Model          string   `json:"model,omitempty"`
	Models         []string `json:"models,omitempty"`
}

var modelName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// Canonical gives both peers the same identity regardless of configuration
// order. A singleton keeps the original wire format and endpoint.
func (id Identity) Canonical() (Identity, error) {
	if id.Provider == "" {
		id.Provider = "codex" // pre-v0.5
	}
	id.AuthMode = account.Mode(id.Provider, id.AuthMode)
	if id.AntigravityMCP && (id.Provider != "antigravity" || id.AuthMode != account.Subscription) {
		return Identity{}, errors.New("Antigravity MCP requires an Antigravity subscription")
	}
	if id.ClaudeSDK && (id.Provider != "claude" || id.AuthMode != account.Subscription) {
		return Identity{}, errors.New("Claude SDK requires a Claude subscription")
	}
	if id.AuthMode == "" {
		return Identity{}, errors.New("unsupported CLI authentication mode")
	}
	if id.Models != nil {
		if id.Model != "" || len(id.Models) == 0 || len(id.Models) > 32 || id.AuthMode != account.Subscription {
			return Identity{}, errors.New("use model or 1..32 subscription models")
		}
		id.Models = slices.Clone(id.Models)
		slices.Sort(id.Models)
		if len(id.Models) == 1 {
			id.Model, id.Models = id.Models[0], nil
		}
	}
	for i, model := range id.ModelIDs() {
		if !modelName.MatchString(model) || (i > 0 && model == id.Models[i-1]) {
			return Identity{}, errors.New("invalid or duplicate runner model")
		}
	}
	return id, nil
}

func (id Identity) ModelIDs() []string {
	if len(id.Models) > 0 {
		return id.Models
	}
	return []string{id.Model}
}

// Pin multi-model calls even if the HTTP peer changes between probes.
// Legacy endpoints must never accept a call meant for a different grant.
func (id Identity) runPath() string {
	id, err := id.Canonical()
	if err != nil {
		return ""
	}
	if id.AntigravityMCP || id.ClaudeSDK || len(id.Models) > 0 {
		raw, _ := json.Marshal(id)
		sum := sha256.Sum256(raw)
		return "/internal/subscriptions/" + id.Provider + "/run/" + hex.EncodeToString(sum[:])
	}
	if id.AuthMode == account.Subscription && id.Provider != "codex" {
		return "/internal/subscriptions/" + id.Provider + "/run"
	}
	return "/internal/run"
}
