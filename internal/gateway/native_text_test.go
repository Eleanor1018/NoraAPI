package gateway

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

func nativeSubscription(t *testing.T, provider, model, url string) *Gateway {
	t.Helper()
	cfg := strings.NewReplacer(`"provider":"codex"`, `"provider":"`+provider+`","auth_mode":"subscription"`,
		`"model":"model"`, `"model":"`+model+`"`, `"connection":"reverse"`, `"connection":"http","url":"`+url+`"`).Replace(reverseConfig)
	g, err := Load(strings.NewReader(cfg))
	if err != nil {
		t.Fatal(err)
	}
	listed := true
	g.pool.ObserveRunner("home", &account.Snapshot{Login: account.Verified, Listed: &listed, CheckedAt: 1}, true)
	return g
}

func TestNativeSubscriptionText(t *testing.T) {
	tokens(t)
	const msg = `{"model":"model","max_tokens":32,"messages":[{"role":"user","content":"private"}]}`
	const content = `{"contents":[{"role":"user","parts":[{"text":"private"}]}]}`
	for _, provider := range []string{"claude", "gemini", "antigravity"} {
		t.Run(provider, func(t *testing.T) {
			stub := new(bridgeStub)
			id := worker.Identity{ID: "home", Provider: provider, Seat: "s", Model: "model", AuthMode: account.Subscription}
			srv := httptest.NewServer(worker.Handler(id, os.Getenv("SECRET"), stub))
			defer srv.Close()
			g := nativeSubscription(t, provider, id.Model, srv.URL)
			h := g.Handler(nil)
			key := newKey(t, h, "CLIENT", `"models":["model"],"max_concurrency":1`)
			models := call(h, "GET", "/v1beta/models", "CLIENT", "")
			if models.Code != 200 || strings.Contains(models.Body.String(), "models/model") != (provider != "claude") {
				t.Fatal("wrong Gemini model visibility", models.Body.String())
			}
			protocol, unary, stream, body := "gemini", "/v1/models/model:generateContent", "/v1beta/models/model:streamGenerateContent?alt=sse", content
			end, usage, invalid, failure := "STOP", `"promptTokenCount":12`, "INVALID_ARGUMENT", "UNAVAILABLE"
			tools, media := `"tools":[{"functionDeclarations":[{"name":"read"}]}]`, `{"inlineData":{"data":"AAAA","mimeType":"image/png"}}`
			other, wrong := "/v1/messages", msg
			if provider == "claude" {
				other, wrong = unary, content
				protocol, unary, stream, body = "anthropic", "/v1/messages", "/v1/messages", msg
				end, usage, invalid, failure = "end_turn", `"input_tokens":12`, "invalid_request_error", "overloaded_error"
				tools, media = `"tools":[{"name":"read","input_schema":{"type":"object"}}]`, `[{"type":"image","source":{}}]`
			}
			for _, tc := range []struct {
				path, request string
				code          int
				want          string
			}{
				{other, wrong, 404, "error"},
				{"/v1/messages/count_tokens", msg, 404, "not_found_error"},
				{"/v1/chat/completions", msg, 404, "error"},
				{unary, "{" + tools + "," + body[1:], 400, invalid},
				{unary, strings.NewReplacer(`{"text":"private"}`, media, `"private"`, media).Replace(body), 400, invalid},
			} {
				out := call(h, "POST", tc.path, "CLIENT", tc.request)
				if out.Code != tc.code || !strings.Contains(out.Body.String(), tc.want) || stub.hits.Load() != 0 {
					t.Fatalf("invalid request %s reached Runner or wrong error: %d %s", tc.path, out.Code, out.Body.String())
				}
			}
			out := call(h, "POST", unary, "CLIENT", body)
			if out.Code != 200 || out.Flushed || !strings.Contains(out.Body.String(), "hello") || !strings.Contains(out.Body.String(), end) || !strings.Contains(out.Body.String(), usage) {
				t.Fatalf("bad JSON %d %s", out.Code, out.Body.String())
			}
			if provider == "claude" {
				body = `{"stream":true,` + body[1:]
				end = "message_stop"
			}
			for _, fail := range []bool{false, true} {
				if fail {
					body = strings.Replace(body, "private", "private-fail", 1)
				}
				out := call(h, "POST", stream, "CLIENT", body)
				text := out.Body.String()
				if out.Code != 200 || !out.Flushed || !strings.Contains(text, "hello") || strings.Contains(text, "private") ||
					strings.Contains(text, failure) != fail || strings.Contains(text, end) == fail || strings.Contains(text, usage) == fail {
					t.Fatalf("bad SSE %d %s", out.Code, text)
				}
				rows := requestLog(t, h, "?request_id="+out.Header().Get("X-Request-ID"), "private", "hello", os.Getenv("CLIENT")).Items
				if len(rows) != 1 || rows[0].KeyID != key || rows[0].Provider != provider || rows[0].Protocol != protocol ||
					rows[0].Backend != id.ID || !rows[0].Stream || rows[0].FirstMS == nil || (rows[0].Outcome == telemetry.Completed) == fail ||
					!fail && (rows[0].Usage.Input == nil || *rows[0].Usage.Input != 12) {
					t.Fatalf("bad trace %+v", rows)
				}
			}
			if stub.hits.Load() != 3 || g.pool.Status().Seats[0].Active != 0 {
				t.Fatal("unexpected dispatch count or retained lease")
			}
		})
	}
}
