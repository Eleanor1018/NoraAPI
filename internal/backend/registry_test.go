package backend

import (
	"net/http"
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
	if r.RegisterModels("first", "s", map[string]Target{"x": {a, e}, "y": {b, e}}) != nil || r.Register("other", "s", "x", b, e) != nil {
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
