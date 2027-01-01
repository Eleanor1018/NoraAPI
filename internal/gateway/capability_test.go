package gateway

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/auth"
	"github.com/Eleanor1018/NoraAPI/internal/backend"
	"github.com/Eleanor1018/NoraAPI/internal/scheduler"
)

func TestAntigravityMixedToolGrants(t *testing.T) {
	tokens(t)
	cfg := strings.Replace(reverseConfig, `"provider":"codex"`, `"provider":"antigravity","auth_mode":"subscription"`, 1)
	g, err := Load(strings.NewReader(cfg))
	if err != nil {
		t.Fatal(err)
	}
	h := g.Handler(nil)
	newKey(t, h, "CLIENT", `"rpm":1,"models":["model"]`)
	const body = `{"model":"model","input":"read","stream":true,"tools":[{"type":"function","name":"read","parameters":{"type":"object"}}]}`
	send := func(input string) int {
		req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(input))
		req.Header.Set("Authorization", "Bearer "+os.Getenv("CLIENT"))
		req.Header.Set("Thread-Id", "private")
		out := httptest.NewRecorder()
		h.ServeHTTP(out, req)
		return out.Code
	}
	if code := send(body); code != 400 {
		t.Fatal("no tool grant", code)
	}
	for _, alias := range []string{"Tools", "toolſ"} {
		if code := send(strings.Replace(body, "tools", alias, 1)); code != 400 {
			t.Fatal("ambiguous tool declaration", code)
		}
	}
	secret := os.Getenv("SECRET") + "-other"
	add := `{"kind":"runner","seat":"s","id":"mcp","model":"model","protocol":"responses","provider":"antigravity","auth_mode":"subscription","antigravity_mcp":true,"connection":"reverse","secret":"` + secret + `"}`
	if code := call(h, "POST", "/admin/api/backends", "ADMIN", add).Code; code != 201 {
		t.Fatal("add tool replica", code)
	}
	if code := send(strings.Replace(body, "true", "false", 1)); code != 400 {
		t.Fatal("accepted non-streaming tool request", code)
	}
	listed := true
	for _, id := range []string{"mcp", "home"} {
		g.pool.ObserveRunner(id, &account.Snapshot{Login: account.Verified, CheckedAt: 1, Listed: &listed}, true)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &fields); err != nil {
		t.Fatal(err)
	}
	key := auth.Key(os.Getenv("CLIENT"))
	a, reason := g.admit(key, "model", backend.Responses, fields, false)
	if reason != "" || a.require != scheduler.AntigravityMCP {
		t.Fatal("unsupported probes spent budget", reason)
	}
	defer g.releaseKey(a.key)
	if _, reason := g.dispatchTarget(a, key, "model", backend.Responses, "home"); reason != "client_tools_unsupported" {
		t.Fatal("accepted text-only lease", reason)
	}
	if target, reason := g.dispatchTarget(a, key, "model", backend.Responses, "mcp"); reason != "" || !target.AntigravityMCP {
		t.Fatal("lost tool grant", reason)
	}
}
