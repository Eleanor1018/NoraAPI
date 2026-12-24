package codex

import (
	"errors"
	"strings"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

var (
	errLogin    = errors.New("codex login required")
	errMismatch = errors.New("unexpected codex account")
)

func (s *rpc) verifyAccount(expected string) error {
	var auth struct {
		Account          *struct{ Type, Email string }
		WorkspaceRouting struct{ ChatGPTAccountID string }
	}
	if s.call("account/read", object{"refreshToken": false}, &auth) != nil {
		return turn.ErrUnavailable
	}
	if auth.Account == nil || auth.Account.Type != "chatgpt" {
		return errLogin
	}
	if expected == "" || !strings.EqualFold(auth.Account.Email, expected) {
		return errMismatch
	}
	s.accountID = auth.WorkspaceRouting.ChatGPTAccountID
	return nil
}

type rateWindow struct {
	UsedPercent                  *int
	WindowDurationMins, ResetsAt int64
}

func (w rateWindow) sanitized() *account.Window {
	out := &account.Window{Used: w.UsedPercent, Minutes: w.WindowDurationMins, Reset: w.ResetsAt}
	if !out.Valid() {
		return nil
	}
	return out
}

// Only consume the account-wide, backwards-compatible window pair. Other
// buckets, reset credits, and sparse notifications cannot establish recovery.
func (s *rpc) inspect(model string) account.Snapshot {
	out := account.Snapshot{CheckedAt: time.Now().Unix(), Login: account.Verified}
	var limits struct {
		AccountID            string
		OrdinaryUsageAllowed *bool
		RateLimits           struct{ Primary, Secondary rateWindow }
	}
	if s.call("account/rateLimits/read", object{"excludeResetCreditDetails": true}, &limits) == nil {
		if s.accountID != "" && limits.AccountID != "" && s.accountID != limits.AccountID {
			out.Login = account.Mismatch
			return out
		}
		out.Allowed = limits.OrdinaryUsageAllowed
		out.Limited = out.Allowed != nil && !*out.Allowed
		out.Primary = limits.RateLimits.Primary.sanitized()
		out.Secondary = limits.RateLimits.Secondary.sanitized()
	}
	out.Listed = s.listed(model)
	return out
}

// A truncated list or an unsupported call provides no negative evidence.
func (s *rpc) listed(model string) *bool {
	params := object{"limit": 100, "includeHidden": true}
	for range 8 {
		var page struct {
			Data       []struct{ ID, Model string }
			NextCursor string
		}
		if s.call("model/list", params, &page) != nil || page.Data == nil {
			return nil
		}
		for _, m := range page.Data {
			if m.ID == model || m.Model == model {
				listed := true
				return &listed
			}
		}
		if page.NextCursor == "" {
			return new(bool)
		}
		params["cursor"] = page.NextCursor
	}
	return nil
}
