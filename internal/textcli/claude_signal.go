package textcli

import (
	"encoding/json"
	"math"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// Inspect only structured control fields. Assistant text and the result body
// may contain user-supplied examples of errors or entire JSON events.
func claudeSignal(line []byte, a *account.Snapshot) error {
	var msg struct {
		Type, Subtype, APIKeySource, Error string
		APIErrorStatus                     int `json:"api_error_status"`
		RateLimit                          struct {
			Status        string
			RateLimitType string
			Utilization   json.RawMessage
			ResetsAt      json.RawMessage
		} `json:"rate_limit_info"`
	}
	if json.Unmarshal(line, &msg) != nil {
		return nil
	}
	switch msg.Type {
	case "system":
		if msg.Subtype == "init" && msg.APIKeySource != "" && msg.APIKeySource != "none" {
			return account.ErrMismatch
		}
	case "assistant":
		switch msg.Error {
		case "authentication_failed":
			return account.ErrLogin
		case "oauth_org_not_allowed":
			return account.ErrMismatch
		case "rate_limit":
			return turn.ErrQuota
		}
	case "result":
		if msg.APIErrorStatus == 401 {
			return account.ErrLogin
		}
	case "rate_limit_event":
		limit := msg.RateLimit
		switch limit.Status {
		case "allowed", "allowed_warning", "rejected":
			if a != nil {
				claudeWindow(a, limit.RateLimitType, limit.Utilization, limit.ResetsAt)
			}
			if limit.Status == "rejected" {
				return turn.ErrQuota
			}
		}
	}
	return nil
}

// Model-specific or overage limits do not describe an account-wide window.
// Invalid optional numbers cannot override a rejection or a previous reading.
func claudeWindow(a *account.Snapshot, kind string, utilization, resetsAt []byte) {
	var fraction *float64
	if json.Unmarshal(utilization, &fraction) != nil || fraction == nil || *fraction < 0 || *fraction > 1 {
		return
	}
	used := int(math.Round(*fraction * 100))
	w := &account.Window{Used: &used, ObservedAt: time.Now().Unix()}
	if len(resetsAt) != 0 && (json.Unmarshal(resetsAt, &w.Reset) != nil || !w.Valid()) {
		return
	}
	switch kind {
	case "five_hour":
		w.Minutes, a.Primary = 5*60, w
	case "seven_day":
		w.Minutes, a.Secondary = 7*24*60, w
	}
}
