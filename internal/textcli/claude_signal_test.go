package textcli

import (
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestClaudeStructuredFailures(t *testing.T) {
	for _, tc := range []struct {
		frame string
		want  error
	}{
		{`{"type":"system","subtype":"init","apiKeySource":"none"}`, nil},
		{`{"type":"system","subtype":"init","apiKeySource":"/login managed key"}`, account.ErrMismatch},
		{`{"type":"assistant","error":"authentication_failed","is_api_error_message":true}`, account.ErrLogin},
		{`{"type":"assistant","error":"oauth_org_not_allowed"}`, account.ErrMismatch},
		{`{"type":"assistant","error":"rate_limit"}`, turn.ErrQuota},
		{`{"type":"result","subtype":"success","is_error":true,"api_error_status":401}`, account.ErrLogin},
		{`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","errorCode":"credits_required"}}`, turn.ErrQuota},
		{`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","utilization":"invalid"}}`, turn.ErrQuota},
		{`{"type":"assistant","error":"overloaded"}`, nil},
		{`{"type":"assistant","error":"model_not_found"}`, nil},
		{`{"type":"result","api_error_status":429}`, nil},
		{`{"type":"system","subtype":"api_retry","error":"rate_limit"}`, nil},
		{`{"type":"result","result":"authentication_failed /login 401 rate_limit"}`, nil},
		{`{"type":"assistant","message":{"error":"authentication_failed","content":[{"type":"text","text":"rate_limit"}]}}`, nil},
	} {
		if err := claudeSignal([]byte(tc.frame), &account.Snapshot{}); err != tc.want {
			t.Errorf("%s: got %v want %v", tc.frame, err, tc.want)
		}
	}
}

func TestClaudeQuotaWindows(t *testing.T) {
	a := account.Snapshot{CheckedAt: 1, Login: account.Verified, Plan: "pro"}
	event := func(info string) error {
		return claudeSignal([]byte(`{"type":"rate_limit_event","rate_limit_info":`+info+`}`), &a)
	}
	if err := event(`{"status":"allowed_warning","rateLimitType":"five_hour","utilization":0.876,"resetsAt":1900000000}`); err != nil {
		t.Fatal(err)
	}
	if err := event(`{"status":"allowed","rateLimitType":"seven_day","utilization":0}`); err != nil {
		t.Fatal(err)
	}
	for _, info := range []string{
		`{"status":"allowed","rateLimitType":"five_hour"}`,
		`{"status":"unknown","rateLimitType":"five_hour","utilization":0.6}`,
		`{"status":"allowed","rateLimitType":"five_hour","utilization":null}`,
		`{"status":"allowed","rateLimitType":"five_hour","utilization":1.2}`,
		`{"status":"allowed","rateLimitType":"five_hour","utilization":0.3,"resetsAt":-9}`,
		`{"status":"allowed","rateLimitType":"seven_day_opus","utilization":0.4}`,
		`{"status":"allowed","rateLimitType":"overage","utilization":0.4}`,
	} {
		if err := event(info); err != nil {
			t.Fatal(err)
		}
	}
	if !a.Valid() || a.Primary == nil || *a.Primary.Used != 88 || a.Primary.Minutes != 300 || a.Primary.Reset != 1900000000 ||
		a.Secondary == nil || *a.Secondary.Used != 0 || a.Secondary.Minutes != 10080 || a.Secondary.Reset != 0 {
		t.Fatalf("windows: %+v %+v", a.Primary, a.Secondary)
	}
	before := a.Primary
	if err := event(`{"status":"rejected","rateLimitType":"five_hour","utilization":1}`); err != turn.ErrQuota ||
		a.Limited || a.Allowed != nil || *a.Primary.Used != 100 || *before.Used != 88 {
		t.Fatalf("rejection changed prior snapshot or recovery state: %+v %v", a, err)
	}
}
