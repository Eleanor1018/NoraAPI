package account

import "errors"

const (
	Subscription = "subscription"
	APIKey       = "api_key"
)

var (
	ErrRestartRequired = errors.New("local status cannot clear remote authentication rejection")
	ErrLogin           = errors.New("CLI login required")
	ErrMismatch        = errors.New("unexpected CLI account")
)

// Mode preserves the original billing path for registrations and heartbeats
// that predate auth_mode. Empty means an unsupported combination.
func Mode(provider, requested string) string {
	switch provider {
	case "codex", "antigravity":
		if requested == "" || requested == Subscription {
			return Subscription
		}
	case "claude", "gemini":
		if requested == "" || requested == APIKey {
			return APIKey
		}
		if requested == Subscription {
			return Subscription
		}
	}
	return ""
}

// Plan allows only documented identifiers. Never pass arbitrary CLI output
// through to a heartbeat, even if a provider changes the shape of its response.
func Plan(name string) string {
	switch name {
	case "free", "go", "plus", "pro", "prolite", "promax", "max", "team", "business", "enterprise", "edu", "edu_plus", "edu_pro",
		"self_serve_business_prolite", "self_serve_business_usage_based", "ent26", "hc_consumption", "law", "finserv",
		"enterprise_cbp_automation", "enterprise_cbp_usage_based", "sci", "sci_plus":
		return name
	}
	return ""
}
