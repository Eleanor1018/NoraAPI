package textcli

import (
	"reflect"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestGeminiSignals(t *testing.T) {
	for _, tc := range []struct {
		event string
		want  error
	}{
		{`{"type":"result","status":"error","error":{"type":"FatalAuthenticationError"}}`, account.ErrLogin},
		{`{"type":"result","status":"error","error":{"type":"Error","message":"[API Error: expired (Status: UNAUTHENTICATED)]"}}`, account.ErrLogin},
		{`{"type":"result","status":"error","error":{"type":"Error","message":"[API Error: Request had invalid authentication credentials. Expected OAuth 2 access token.]"}}`, account.ErrLogin},
		{`{"type":"result","status":"error","error":{"type":"TerminalQuotaError"}}`, turn.ErrQuota},
		{`{"type":"result","status":"error","error":{"type":"Error","message":"[API Error: You have exhausted your daily quota on this model.]"}}`, turn.ErrQuota},
		{`{"type":"result","status":"error","error":{"type":"Error","message":"[API Error: 429 (Status: RESOURCE_EXHAUSTED)]"}}`, nil},
		{`{"type":"result","status":"error","error":{"type":"TerminalQuotaError","message":"MODEL_CAPACITY_EXHAUSTED"}}`, nil},
		{`{"type":"result","status":"error","error":{"type":"TerminalQuotaError","message":"Capacity exceeded"}}`, nil},
		{`{"type":"result","status":"error","error":{"type":"RetryableQuotaError"}}`, nil},
		{`{"type":"error","severity":"warning","error":{"type":"TerminalQuotaError"}}`, nil},
		{`{"type":"result","status":"success","error":{"type":"TerminalQuotaError"}}`, nil},
		{`{"type":"message","role":"assistant","content":"FatalAuthenticationError","error":{"type":"TerminalQuotaError"}}`, nil},
		{`not-json`, nil},
	} {
		var a account.Snapshot
		if got := geminiSignal([]byte(tc.event), &a); got != tc.want || !reflect.DeepEqual(a, account.Snapshot{}) {
			t.Errorf("%s: got %v %+v", tc.event, got, a)
		}
	}
}
