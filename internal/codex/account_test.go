package codex

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestAccountSnapshot(t *testing.T) {
	var calls bytes.Buffer
	s := newRPC(&calls, strings.NewReader(`{"id":1,"result":{"account":{"type":"chatgpt","email":"Only@runner.invalid"},"workspaceRouting":{"chatgptAccountId":"private"}}}
{"method":"account/rateLimits/updated","params":{"rateLimits":{"primary":{"usedPercent":90}}}}
{"id":2,"result":{"accountId":"private","ordinaryUsageAllowed":false,"rateLimits":{"planType":"plus","primary":{"usedPercent":0,"windowDurationMins":300,"resetsAt":1900000000},"secondary":{"usedPercent":86},"credits":{"balance":"private"}}}}
{"id":3,"result":{"data":[{"id":"other"}],"nextCursor":"private"}}
{"id":4,"result":{"data":[{"model":"target"}]}}
`))
	if err := s.verifyAccount("only@runner.invalid", ""); err != nil {
		t.Fatal(err)
	}
	a := s.limits()
	s.listModels(&a, []string{"target"})
	if a.Plan != "plus" || !a.Valid() || !a.Blocked() || a.Listed == nil || !*a.Listed || *a.Primary.Used != 0 || a.Primary.Minutes != 300 || a.Primary.Reset != 1900000000 || *a.Secondary.Used != 86 {
		t.Fatal(a)
	}
	raw, _ := json.Marshal(a)
	if strings.Contains(string(raw), "private") || strings.Contains(string(raw), "@") || !strings.Contains(calls.String(), `"cursor":"private"`) || strings.Contains(calls.String(), "turn/start") {
		t.Fatal("unexpected fields or rpc")
	}
}

func TestAccountUnknownAndDenied(t *testing.T) {
	for input, want := range map[string]error{
		`{"id":1,"result":{"account":null}}`:                                   errLogin,
		`{"id":1,"result":{"account":{"type":"chatgpt","email":"different"}}}`: errMismatch,
		`{"id":1,"error":{}}`:                                                  turn.ErrUnavailable,
	} {
		if got := newRPC(&bytes.Buffer{}, strings.NewReader(input)).verifyAccount("expected", ""); got != want {
			t.Fatalf("got %v want %v", got, want)
		}
	}
	for _, input := range []string{`{"id":1,"error":{}}`, `{"id":1,"result":{"rateLimits":{"primary":{"usedPercent":-1},"secondary":{"usedPercent":110}}}}`} {
		s := newRPC(&bytes.Buffer{}, strings.NewReader(input+"\n"+`{"id":2,"result":{"data":[]}}`))
		a := s.limits()
		s.listModels(&a, []string{"target"})
		if a.Blocked() || a.Primary != nil || a.Secondary != nil || a.Allowed != nil || a.Listed == nil || *a.Listed {
			t.Fatal(a)
		}
	}
	s := newRPC(&bytes.Buffer{}, strings.NewReader(`{"id":1,"result":{"accountId":"unexpected","ordinaryUsageAllowed":true}}`))
	s.accountID = "expected"
	if a := s.limits(); a.Login != account.Mismatch || a.Allowed != nil || !a.Blocked() {
		t.Fatal(a)
	}
}

func TestAuthDenialRequiresAuthenticatedRecovery(t *testing.T) {
	m := new(account.Monitored)
	for _, raw := range []string{
		`{"id":1,"error":{"code":401}}`,
		`{"id":1,"error":{"code":-32603,"data":{"codexErrorInfo":"unauthorized"}}}`,
		`{"id":1,"error":{"code":-32603,"data":{"httpStatusCode":401}}}`,
	} {
		s := newRPC(&bytes.Buffer{}, strings.NewReader(raw))
		a := s.limits()
		if a.Login != account.LoginRequired {
			t.Fatal(a)
		}
		m.Observe(a)
	}
	// Cached identity plus a failed usage request is not authenticated recovery.
	for _, raw := range []string{`{"id":1,"error":{"message":"unauthorized 401"}}`, `{"id":1,"result":{}}`} {
		s := newRPC(&bytes.Buffer{}, strings.NewReader(raw))
		a := s.limits()
		if a.Login != account.Unconfirmed || a.Blocked() {
			t.Fatal("ambiguous probe classified as an auth decision")
		}
		m.Observe(a)
		if !m.AccountStatus().Blocked() {
			t.Fatal("lost auth block")
		}
	}
	s := newRPC(&bytes.Buffer{}, strings.NewReader(`{"id":1,"result":{"rateLimits":{}}}`))
	m.Observe(s.limits())
	if m.AccountStatus().Blocked() {
		t.Fatal("authenticated recovery not accepted")
	}
}

func TestTurnAuthDenial(t *testing.T) {
	for _, raw := range []string{
		`{"method":"turn/completed","params":{"threadId":"t","turn":{"status":"failed","error":{"codexErrorInfo":"unauthorized"}}}}`,
		`{"method":"turn/completed","params":{"threadId":"t","turn":{"status":"failed","error":{"codexErrorInfo":{"httpConnectionFailed":{"httpStatusCode":401}}}}}}`,
		`{"method":"error","params":{"threadId":"t","willRetry":false,"error":{"codexErrorInfo":"unauthorized"}}}`,
	} {
		s := newRPC(&bytes.Buffer{}, strings.NewReader(raw))
		if err := s.stream("t", "", nil, nil); err != errLogin {
			t.Fatal(err)
		}
	}
	s := newRPC(&bytes.Buffer{}, strings.NewReader(`{"method":"error","params":{"threadId":"t","willRetry":true,"error":{"codexErrorInfo":"unauthorized"}}}
{"method":"turn/completed","params":{"threadId":"t","turn":{"status":"completed"}}}`))
	if err := s.stream("t", "", nil, nil); err != nil {
		t.Fatal(err)
	}
}

func TestConnectionAuthErrors(t *testing.T) {
	for _, kind := range []string{"httpConnectionFailed", "responseStreamConnectionFailed", "responseStreamDisconnected", "responseTooManyFailedAttempts"} {
		for _, code := range []int{401, 429, 503} {
			info, _ := json.Marshal(object{kind: object{"httpStatusCode": code}})
			if unauthorized(info) != (code == 401) {
				t.Fatalf("%s status %d", kind, code)
			}
		}
	}
}

func TestCodexPlanWhitelist(t *testing.T) {
	for _, name := range []string{"pro", "person@invalid.example"} {
		s := newRPC(&bytes.Buffer{}, strings.NewReader(`{"id":1,"result":{"account":{"email":"owner","type":"chatgpt","planType":"`+name+`"}}}
{"id":2,"result":{"rateLimits":{"planType":"sensitive"}}}`))
		if err := s.verifyAccount("owner", ""); err != nil {
			t.Fatal(err)
		}
		if a := s.limits(); a.Plan != account.Plan(name) || !a.Valid() {
			t.Fatalf("unexpected plan %q", a.Plan)
		}
	}
}

func TestPinnedPlanBeforeTurn(t *testing.T) {
	for _, plan := range []string{"free", "plus", "", "unknown"} {
		msg := `{"id":1,"result":{"account":{"type":"chatgpt","email":"expected","planType":"` + plan + `"}}}`
		err := newRPC(&bytes.Buffer{}, strings.NewReader(msg)).verifyAccount("expected", "free")
		if (plan == "free" && err != nil) || (plan != "free" && err != errMismatch) {
			t.Fatalf("plan %q: %v", plan, err)
		}
	}
}

func TestCatalogProjectsOnlyGrantedModels(t *testing.T) {
	for _, last := range []string{`{"id":2,"result":{"data":[{"model":"second"}]}}`, `{"id":2,"error":{}}`} {
		var calls bytes.Buffer
		s := newRPC(&calls, strings.NewReader(`{"id":1,"result":{"data":[{"id":"first"},{"id":"hidden"}],"nextCursor":"more"}}
`+last))
		a := account.Snapshot{Login: account.Verified, CheckedAt: 1}
		models := []string{"first", "second", "missing"}
		s.listModels(&a, models)
		if strings.Contains(last, "error") {
			if a.ModelListings != nil {
				t.Fatal("partial catalog published")
			}
			continue
		}
		if !a.ValidFor(models) || a.Listed != nil || !a.ModelListings["first"] || !a.ModelListings["second"] || a.ModelListings["missing"] ||
			!a.CanDispatchModel("codex", "missing") || strings.Count(calls.String(), "model/list") != 2 {
			t.Fatal("bad catalog projection", a, calls.String())
		}
	}
}
