package textcli

import (
	"encoding/json"
	"strings"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// Only the failed result describes a terminal rejection. Text deltas and
// recoverable warnings can contain the same words. No window is reported.
func geminiSignal(line []byte, _ *account.Snapshot) error {
	var event struct {
		Type, Status string
		Error        struct{ Type, Message string }
	}
	if json.Unmarshal(line, &event) != nil || event.Type != "result" || event.Status != "error" {
		return nil
	}
	message := event.Error.Message
	switch event.Error.Type {
	case "FatalAuthenticationError":
		return account.ErrLogin
	case "TerminalQuotaError":
		// Gemini's own classifyFailureKind treats capacity failures as
		// transient even when wrapped in TerminalQuotaError.
		lower := strings.ToLower(message)
		if strings.Contains(lower, "model_capacity_") || strings.Contains(lower, "exhausted your capacity") || strings.Contains(lower, "capacity exceeded") {
			return nil
		}
		return turn.ErrQuota
	case "Error":
		// The headless command normalizes some typed Google errors to Error.
		// Match only the CLI's explicit API diagnostics, never a generic 429.
		if !strings.HasPrefix(message, "[API Error: ") {
			return nil
		}
		switch {
		case strings.HasSuffix(message, " (Status: UNAUTHENTICATED)]"),
			strings.HasPrefix(message, "[API Error: Request had invalid authentication credentials."):
			return account.ErrLogin
		case strings.HasPrefix(message, "[API Error: You have exhausted your daily quota on this model."):
			return turn.ErrQuota
		}
	}
	return nil
}
