package backend

import (
	"net/http"
	"slices"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
)

func TestRoutingBoundary(t *testing.T) {
	r := NewRegistry()
	e := Endpoint{Execute: func(http.ResponseWriter, *http.Request, []byte, *telemetry.Record) error { return nil }}
	a := Route{Kind: "runner", Protocol: Responses, Provider: "codex", UpstreamModel: "m"}
	b := Route{Kind: "api", Protocol: Responses, Provider: "openai", UpstreamModel: "m"}
	if r.Register("a", "s", "m", a, e) != nil || r.Register("replica", "s", "m", a, e) != nil {
		t.Fatal("compatible replicas rejected")
	}
	if r.Register("x", "s", "m", b, e) == nil || r.Register("a", "other", "m", a, e) == nil {
		t.Fatal("overlapping billing route or duplicate id accepted")
	}
	if r.Register("y", "other", "m", b, e) != nil {
		t.Fatal("unrelated seat blocked")
	}
	if got, ok := r.Resolve("s", "m"); !ok || got != a {
		t.Fatal(got)
	}
}

func TestRegistryReplacesOnlySelectedConnection(t *testing.T) {
	r := NewRegistry()
	e := Endpoint{Execute: func(http.ResponseWriter, *http.Request, []byte, *telemetry.Record) error { return nil }}
	a := Route{Kind: "api", Protocol: Responses, Provider: "vendor", UpstreamModel: "v1"}
	b := a
	b.UpstreamModel = "v2"
	if r.RegisterModels("first", "s", map[string]Target{"x": {a, e}, "y": {b, e}}, false) != nil || r.Register("other", "s", "x", b, e) != nil {
		t.Fatal("failed to register model mappings")
	}
	stage := r.Clone()
	stage.Remove("first")
	if _, ok := stage.Resolve("s", "y"); ok || stage.Target("s", "x", "first") != nil || r.Target("s", "x", "first").UpstreamModel != "v1" || r.Target("s", "y", "first").UpstreamModel != "v2" || stage.Target("s", "x", "other") != r.Target("s", "x", "other") {
		t.Fatal("registry swap leaked across replicas or snapshots")
	}
	b.Protocol = Chat
	if stage.Register("bad", "s", "x", b, e) == nil {
		t.Fatal("mixed API protocols")
	}
}

func TestDraftPreservesBillingBoundaryAndTargetIdentity(t *testing.T) {
	r := NewRegistry()
	e := Endpoint{Execute: func(http.ResponseWriter, *http.Request, []byte, *telemetry.Record) error { return nil }}
	api := Route{Kind: "api", Provider: "vendor", Protocol: Responses, UpstreamModel: "actual"}
	if err := r.RegisterModels("draft", "s", map[string]Target{"m": {api, e}}, true); err != nil {
		t.Fatal(err)
	}
	original := r.Target("s", "m", "draft")
	if original == nil || r.PublishedTarget("s", "m", "draft", api.policy()) != nil {
		t.Fatal("trial target missing or already public")
	}
	mixed := r.Clone()
	if err := mixed.Register("cli", "s", "m", Route{Kind: "runner", Protocol: Responses}, e); err != nil {
		t.Fatal("an unpublished draft reserved the alias", err)
	}
	if model, peer := mixed.SetPending("draft", false); model != "m" || peer != "cli" || mixed.PublishedTarget("s", "m", "draft", api.policy()) != nil {
		t.Fatal("activation allowed implicit CLI / API overlap")
	}
	next := r.Clone()
	if _, peer := next.SetPending("draft", false); peer != "" {
		t.Fatal("activation conflict")
	}
	if next.PublishedTarget("s", "m", "draft", api.policy()) != original ||
		next.PublishedTarget("s", "m", "draft", Route{Kind: "api", Protocol: Chat}) != nil ||
		r.PublishedTarget("s", "m", "draft", api.policy()) != nil {
		t.Fatal("publication changed the binding, admitted a stale policy or mutated the old snapshot")
	}
}

func TestNativeIngressMatrix(t *testing.T) {
	for _, tc := range []struct {
		route  Route
		accept []string
	}{
		{Route{Kind: "runner", Provider: "codex", Protocol: Responses}, []string{Responses, Anthropic, Gemini}},
		{Route{Kind: "runner", Provider: "claude", Protocol: Responses, AuthMode: "subscription"}, []string{Responses, Anthropic}},
		{Route{Kind: "runner", Provider: "gemini", Protocol: Responses, AuthMode: "subscription"}, []string{Responses, Gemini}},
		{Route{Kind: "runner", Provider: "antigravity", Protocol: Responses}, []string{Responses, Gemini}},
		{Route{Kind: "runner", Provider: "claude", Protocol: Responses}, []string{Responses}},
		{Route{Kind: "runner", Provider: "gemini", Protocol: Responses, AuthMode: "api_key"}, []string{Responses}},
		{Route{Kind: "api", Provider: "codex", Protocol: Responses}, []string{Responses}},
		{Route{Kind: "api", Provider: "anthropic", Protocol: Anthropic}, []string{Anthropic}},
		{Route{Kind: "api", Provider: "google", Protocol: Gemini}, []string{Gemini}},
		{Route{Kind: "api", Provider: "deepseek", Protocol: Chat}, []string{Chat}},
	} {
		for _, p := range []string{Anthropic, Gemini, Responses, Chat, "unknown"} {
			if got := tc.route.Accepts(p); got != slices.Contains(tc.accept, p) {
				t.Fatalf("%+v accepts %s = %v", tc.route, p, got)
			}
		}
	}
}

func TestToolCapabilitiesArePerRunner(t *testing.T) {
	for _, provider := range []string{"claude", "antigravity"} {
		r := NewRegistry()
		e := Endpoint{Execute: func(http.ResponseWriter, *http.Request, []byte, *telemetry.Record) error { return nil }}
		plain := Route{Kind: "runner", Provider: provider, Protocol: Responses, AuthMode: "subscription", UpstreamModel: "m"}
		tools := plain
		tools.ClaudeSDK, tools.AntigravityMCP = provider == "claude", provider == "antigravity"
		if r.Register("tools", "s", "m", tools, e) != nil || r.Register("plain", "s", "m", plain, e) != nil {
			t.Fatal("mixed capability replicas rejected")
		}
		policy, ok := r.Resolve("s", "m")
		if !ok || policy != plain || r.PublishedTarget("s", "m", "tools", policy).Route != tools || r.PublishedTarget("s", "m", "plain", policy).Route != plain {
			t.Fatal("capability lost or applied to all replicas")
		}
		wrong := tools
		wrong.UpstreamModel = "other"
		if r.Register("wrong", "s", "m", wrong, e) == nil {
			t.Fatal("model remapped")
		}
	}
}
