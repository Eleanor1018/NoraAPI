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
