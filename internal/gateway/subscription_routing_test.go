package gateway

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

// A native client, two accounts and two models, all using the real HTTP
// registration, health, authorization, dispatch and request log paths.
func TestGeminiSubscriptionRouting(t *testing.T) {
	tokens(t)
	g, err := Load(strings.NewReader(bootstrap))
	if err != nil {
		t.Fatal(err)
	}
	h := g.Handler(nil)
	if call(h, "POST", "/admin/api/seats", "ADMIN", `{"id":"s","capacity":2}`).Code != 201 {
		t.Fatal("seat")
	}
	sources := map[string]*accountStub{"east": {}, "west": {}}
	for name, source := range sources {
		id := worker.Identity{ID: name, Seat: "s", Provider: "antigravity", AuthMode: account.Subscription, Models: []string{"beta", "alpha"}}
		secret := os.Getenv("SECRET") + name
		srv := httptest.NewServer(worker.Handler(id, secret, source))
		t.Cleanup(srv.Close)
		add := `{"id":"` + name + `","seat":"s","provider":"antigravity","kind":"runner","auth_mode":"subscription","protocol":"responses","connection":"http","url":"` + srv.URL + `","secret":"` + secret + `",` + runnerGrant + `}`
		if got := call(h, "POST", "/admin/api/backends", "ADMIN", add); got.Code != 201 {
			t.Fatal("register", name, got.Code)
		}
	}
	newKey(t, h, "CLIENT", `"models":["alpha"]`)
	if call(h, "PUT", "/admin/api/workers/east/scheduling", "ADMIN", `{"priority":9,"weight":3,"reserve_percent":10}`).Code != 204 {
		t.Fatal("policy")
	}
	observe := func(name string, alpha bool, used int) {
		t.Helper()
		report := &account.Snapshot{Login: account.Verified, CheckedAt: time.Now().Unix(), ModelListings: map[string]bool{"alpha": alpha, "beta": true}, Primary: &account.Window{Used: &used}}
		sources[name].current.Store(report)
		a, ok := g.backends.Probe(name)(t.Context())
		if !ok {
			t.Fatal("identity", name)
		}
		g.pool.ObserveRunner(name, a, ok)
	}
	const body = `{"contents":[{"role":"user","parts":[{"text":"private-input"}]}]}`
	send := func(thread, backend, selection, miss string) {
		t.Helper()
		req := httptest.NewRequest("POST", "/v1beta/models/alpha:generateContent", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+os.Getenv("CLIENT"))
		req.Header.Set("X-Session-Id", thread)
		out := httptest.NewRecorder()
		h.ServeHTTP(out, req)
		if out.Code != 200 || !strings.Contains(out.Body.String(), "private-output") {
			t.Fatal("dispatch", out.Code, out.Body.String())
		}
		rows := requestLog(t, h, "?request_id="+out.Header().Get("X-Request-ID"), thread, "private-input", "private-output").Items
		if len(rows) != 1 || rows[0].Backend != backend || rows[0].Selection != selection || rows[0].AffinityMiss != miss {
			t.Fatalf("want %s %s %s, got %+v", backend, selection, miss, rows)
		}
	}
	observe("west", true, 5)
	observe("east", true, 10)
	if got := call(h, "POST", "/v1beta/models/beta:generateContent", "CLIENT", body); got.Code != 404 {
		t.Fatal("runner grant overrode the client key", got.Code)
	}
	// Reject unsupported tools before any Runner call. The next valid
	// request on this thread must still be a fresh scheduling decision.
	bad := strings.Replace(body, "{", `{"tools":[{"functionDeclarations":[{"name":"read"}]}],`, 1)
	req := httptest.NewRequest("POST", "/v1beta/models/alpha:generateContent", strings.NewReader(bad))
	req.Header.Set("Authorization", "Bearer "+os.Getenv("CLIENT"))
	req.Header.Set("X-Session-Id", "private-a")
	out := httptest.NewRecorder()
	h.ServeHTTP(out, req)
	rejected := requestLog(t, h, "?request_id="+out.Header().Get("X-Request-ID"), "private-a", "private-input").Items
	if out.Code != 400 || len(rejected) != 1 || rejected[0].Reason != "client_tools_unsupported" || rejected[0].Model != "alpha" || rejected[0].Provider != "antigravity" || rejected[0].Backend != "" || rejected[0].Selection != "" || g.pool.Status().Failed != 0 {
		t.Fatalf("local protocol rejection counted as dispatch: %+v", rejected)
	}
	send("private-a", "east", "priority", "")
	observe("east", true, 95)
	send("private-b", "west", "quota", "")
	send("private-a", "east", "affinity", "")
	observe("east", false, 10) // beta stays online, but alpha must move.
	send("private-a", "west", "only", "blocked")
	observe("east", true, 10)
	send("private-a", "west", "affinity", "")
	send("private-c", "east", "priority", "")
}
