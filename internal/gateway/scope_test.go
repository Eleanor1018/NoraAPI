package gateway

import (
	"github.com/Eleanor1018/NoraAPI/internal/auth"
	"github.com/Eleanor1018/NoraAPI/internal/responses"
	"net/http"
	"strings"
	"testing"
)

func TestRunnerScopeBoundaries(t *testing.T) {
	k := newAccessKey(keyInfo{ID: "k", Seat: "s", Project: "p"})
	d := auth.Key("test")
	scope := func(h http.Header) string { return runnerScope(d, k, "anthropic", "m", responses.ReuseHint(h)) }
	base := scope(http.Header{"X-Claude-Code-Session-Id": {"secret"}})
	if len(base) != 64 || strings.Contains(base, "secret") || base != scope(http.Header{"Thread-Id": {"secret"}}) {
		t.Fatal("unstable or raw scope")
	}
	for _, h := range []http.Header{nil, {"Session-Id": {"one", "two"}}, {"Thread-Id": {strings.Repeat("a", 129)}}} {
		if scope(h) != "" {
			t.Fatal("ambiguous scope")
		}
	}
	for _, other := range []string{
		runnerScope(auth.Key("other"), k, "anthropic", "m", "secret"),
		runnerScope(d, k, "gemini", "m", "secret"),
		runnerScope(d, k, "anthropic", "other", "secret"),
		runnerScope(d, k, "anthropic", "m", "other"),
		runnerScope(d, newAccessKey(keyInfo{ID: "k", Seat: "s", Project: "other"}), "anthropic", "m", "secret"),
		runnerScope(d, newAccessKey(keyInfo{ID: "k", Seat: "other", Project: "p"}), "anthropic", "m", "secret"),
	} {
		if other == base || other == "" {
			t.Fatal("lost scope isolation")
		}
	}
}
