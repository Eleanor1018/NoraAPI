package codex

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
)

var (
	errLogin    = account.ErrLogin
	errMismatch = account.ErrMismatch
)

func (s *rpc) verifyAccount(expected string) error {
	var auth struct {
		Account          *struct{ Type, Email, PlanType string }
		WorkspaceRouting struct{ ChatGPTAccountID string }
	}
	if err := s.call("account/read", object{"refreshToken": false}, &auth); err != nil {
		return err
	}
	if auth.Account == nil || auth.Account.Type != "chatgpt" {
		return errLogin
	}
	if expected == "" || !strings.EqualFold(auth.Account.Email, expected) {
		return errMismatch
	}
	s.plan = account.Plan(auth.Account.PlanType)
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
func (s *rpc) limits() account.Snapshot {
	out := account.Snapshot{CheckedAt: time.Now().Unix(), Login: account.Unconfirmed}
	var limits struct {
		AccountID            string
		OrdinaryUsageAllowed *bool
		RateLimits           *struct {
			Primary, Secondary rateWindow
			PlanType           string
		}
	}
	err := s.call("account/rateLimits/read", object{"excludeResetCreditDetails": true}, &limits)
	if errors.Is(err, errLogin) {
		out.Login = account.LoginRequired
		return out
	}
	if err == nil {
		if s.accountID != "" && limits.AccountID != "" && s.accountID != limits.AccountID {
			out.Login = account.Mismatch
			return out
		}
		out.Allowed = limits.OrdinaryUsageAllowed
		out.Limited = out.Allowed != nil && !*out.Allowed
		if limits.RateLimits != nil {
			out.Login = account.Verified
			out.Plan = account.Plan(limits.RateLimits.PlanType)
			if out.Plan == "" {
				out.Plan = s.plan
			}
			out.Primary = limits.RateLimits.Primary.sanitized()
			out.Secondary = limits.RateLimits.Secondary.sanitized()
		} else if !out.Limited {
			out.Allowed = nil
		}
	}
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

// CheckLogin is the explicit deployment check used by the login init container.
// Normal service startup performs this check as part of the first observation.
func (r Runner) CheckLogin(ctx context.Context) error {
	return r.withServer(ctx, func(s *rpc) error {
		switch s.limits().Login {
		case account.Verified:
			return nil // Exhaustion does not invalidate a login.
		case account.LoginRequired:
			return errLogin
		case account.Mismatch:
			return errMismatch
		default:
			return errors.New("could not confirm codex login")
		}
	})
}
