package gateway

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

const runnerGrant = `"models":[{"model":"beta"},{"model":"alpha"}]`

func TestSubscriptionRegistration(t *testing.T) {
	tokens(t)
	cfg := strings.Replace(reverseConfig, `"model":"model"`, runnerGrant, 1)
	g, err := Load(strings.NewReader(cfg))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(g.pool.Models("s"), []string{"alpha", "beta"}) || len(g.reverse) != 1 {
		t.Fatal("missing routes or duplicate connections")
	}
	for _, invalid := range []string{
		runnerGrant + `,"model":"other"`, `"models":[]`, `"model":"m","models":[]`,
		`"models":[{"model":"alpha"},{"model":"alpha"}]`,
		`"models":[{"model":"*"}]`, `"models":[{"model":"alpha","upstream_model":"beta"}]`,
		runnerGrant + `,"capacity":2`, runnerGrant + `,"auth_mode":"api_key"`,
	} {
		if _, err := Load(strings.NewReader(strings.Replace(cfg, runnerGrant, invalid, 1))); err == nil {
			t.Fatal("accepted", invalid)
		}
	}
	if _, err := Load(strings.NewReader(strings.Replace(cfg, "codex", "claude", 1))); err == nil {
		t.Fatal("legacy API-key mode accepted multiple models")
	}
}

func TestSubscriptionModelsRestart(t *testing.T) {
	tokens(t)
	path := filepath.Join(t.TempDir(), "state.db")
	g, h := loadDB(t, path)
	if call(h, "POST", "/admin/api/seats", "ADMIN", `{"id":"s","capacity":3}`).Code != 201 {
		t.Fatal("seat")
	}
	id := worker.Identity{ID: "pod", Seat: "s", Models: []string{"alpha", "beta"}}
	source := new(accountStub)
	source.current.Store(&account.Snapshot{Login: account.Verified, CheckedAt: 1})
	srv := httptest.NewServer(worker.Handler(id, os.Getenv("SECRET"), source))
	defer srv.Close()
	add := `{"id":"pod","seat":"s","provider":"codex","kind":"runner","protocol":"responses","connection":"http","url":"` + srv.URL + `","secret":"` + os.Getenv("SECRET") + `",` + runnerGrant + `}`
	if call(h, "POST", "/admin/api/backends", "ADMIN", add).Code != 201 {
		t.Fatal("register")
	}
	newKey(t, h, "FIRST", `"models":["alpha"]`)
	newKey(t, h, "SECOND", `"models":["beta"]`)
	const drain = "/admin/api/workers/pod/drain"
	if call(h, "PUT", drain, "ADMIN", `{"draining":true}`).Code != 204 {
		t.Fatal("drain")
	}
	g.db.Close()
	g, h = loadDB(t, path)
	w := g.pool.Status().Workers
	if len(w) != 1 || w[0].Capacity != 1 || !w[0].Draining || w[0].Model != "beta" || !slices.Equal(w[0].Models, []string{"beta", "alpha"}) || w[0].Online {
		t.Fatal("wrong inventory after restart", w)
	}
	a, ok := g.backends.Probe("pod")(t.Context())
	if !ok {
		t.Fatal("identity")
	}
	g.pool.ObserveRunner("pod", a, ok)
	post := func(key, model string) int {
		return call(h, "POST", "/v1/responses", key, `{"model":"`+model+`","input":"hello","stream":true}`).Code
	}
	if post("SECOND", "beta") != 503 || post("FIRST", "alpha") != 503 {
		t.Fatal("drain did not cover all models")
	}
	if call(h, "PUT", drain, "ADMIN", `{"draining":false}`).Code != 204 {
		t.Fatal("resume")
	}
	for key, model := range map[string]string{"FIRST": "alpha", "SECOND": "beta"} {
		other := map[string]string{"alpha": "beta", "beta": "alpha"}[model]
		list := call(h, "GET", "/v1/models", key, "").Body.String()
		if !strings.Contains(list, model) || strings.Contains(list, other) || post(key, other) != 404 || post(key, model) != 200 {
			t.Fatal("lost model binding or project key restriction", key, list)
		}
	}
	if g.pool.Status().Workers[0].Completed != 2 || strings.Contains(call(h, "GET", "/admin/api/status", "ADMIN", "").Body.String(), os.Getenv("SECRET")) {
		t.Fatal("shared counters or credential isolation")
	}
}

func TestSubscriptionModelConflictIsAtomic(t *testing.T) {
	tokens(t)
	g, err := Load(strings.NewReader(reverseConfig))
	if err != nil {
		t.Fatal(err)
	}
	h := g.Handler(nil)
	payload := `{"id":"extra","seat":"s","kind":"runner","provider":"claude","auth_mode":"subscription","protocol":"responses","connection":"reverse","secret":"` + strings.Repeat("x", 32) + `","models":[{"model":"first"},{"model":"model"}]}`
	add := func(body string) int { return call(h, "POST", "/admin/api/backends", "ADMIN", body).Code }
	if add(payload) != 400 || g.backends.Has("extra") || len(g.reverse) != 1 || len(g.pool.Models("s")) != 1 {
		t.Fatal("partial registration after a sibling model conflicted")
	}
	if add(strings.Replace(payload, `"model":"model"`, `"model":"second"`, 1)) != 201 || len(g.reverse) != 2 || len(g.pool.Models("s")) != 3 {
		t.Fatal("failed draft consumed the Runner identity or credential")
	}
}
