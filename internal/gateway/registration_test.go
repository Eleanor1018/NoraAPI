package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/auth"
	"github.com/Eleanor1018/NoraAPI/internal/tunnel"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

const regPath = "/admin/api/workers/home/registration"
const drainHome = "/admin/api/workers/home/drain"

func registerHome(t *testing.T, h http.Handler) {
	t.Helper()
	payload := `{"id":"home","seat":"s","kind":"runner","provider":"codex","protocol":"responses","connection":"reverse","model":"luna","secret":"` + os.Getenv("SECRET") + `"}`
	if call(h, "POST", "/admin/api/backends", "ADMIN", payload).Code != 201 {
		t.Fatal("registration failed")
	}
}

func editableRunner(t *testing.T, path string) (*Gateway, http.Handler) {
	t.Helper()
	tokens(t)
	g, h := loadDB(t, path)
	if call(h, "POST", "/admin/api/seats", "ADMIN", `{"id":"s","capacity":1}`).Code != 201 {
		t.Fatal("seat")
	}
	registerHome(t, h)
	return g, h
}

func TestRegistrationLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	g, h := editableRunner(t, path)
	const rotate = `{"revision":1,"rotate_token":true,"models":["luna","sol"]}`
	const drain = `{"draining":true}`
	check := func(method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := call(h, method, path, "ADMIN", body)
		if w.Code != want {
			t.Fatalf("%s %s: %d want %d", method, path, w.Code, want)
		}
		return w
	}
	if call(h, "PUT", regPath, "KEY", rotate).Code != 401 {
		t.Fatal("client key could edit")
	}
	check("PUT", regPath, rotate, 409)
	check("PUT", drainHome, drain, 204)
	for _, bad := range []string{`{"revision":1,"models":[]}`, `{"revision":1,"models":["same","same"]}`, `{"revision":1,"models":["luna"]}`, `{"revision":1,"models":["*"]}`, `{"revision":1,"secret":"forbidden"}`} {
		check("PUT", regPath, bad, 400)
	}
	check("DELETE", regPath, rotate, 400)
	old := g.reverse[auth.Key(os.Getenv("SECRET"))]
	w := check("PUT", regPath, rotate, 200)
	var result struct {
		Revision uint64
		Token    string
	}
	if w.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Revision != 2 || len(result.Token) < 32 || old.lifetime.Err() == nil {
		t.Fatal("missing replacement or old link still active")
	}
	check("PUT", regPath, rotate, 409)
	check("DELETE", regPath, `{"revision":1}`, 409)
	if err := g.db.Close(); err != nil {
		t.Fatal(err)
	}
	g, h = loadDB(t, path)
	s := g.pool.Status().Workers[0]
	if !s.Draining || s.RunnerRevision != 2 || s.Online || !slices.Equal(g.pool.Models("s"), []string{"luna", "sol"}) || g.reverse[auth.Key(result.Token)].link == nil || len(g.reverse) != 1 {
		t.Fatal("registration did not survive restart")
	}
	if raw := check("GET", "/admin/api/status", "", 200).Body.String(); strings.Contains(raw, result.Token) || strings.Contains(raw, os.Getenv("SECRET")) {
		t.Fatal("credential in status")
	}
	if call(h, "GET", "/internal/runners/home/connect", "SECRET", "").Code != 401 {
		t.Fatal("old token accepted")
	}
	check("PUT", regPath, `{"revision":2,"models":["sol"]}`, 200)
	if !slices.Equal(g.pool.Models("s"), []string{"sol"}) || g.reverse[auth.Key(result.Token)].link == nil {
		t.Fatal("model-only change lost credential")
	}
	check("DELETE", regPath, `{"revision":3}`, 204)
	if g.backends.Has("home") || len(g.reverse) > 0 || len(g.pool.Models("s")) != 0 || len(g.state.Draining) > 0 {
		t.Fatal("retirement incomplete")
	}
	g.db.Close()
	g, h = loadDB(t, path)
	if len(g.pool.Status().Workers) > 0 || g.backends.Has("home") {
		t.Fatal("retired registration restored")
	}
	registerHome(t, h)
	check("PUT", drainHome, drain, 204)
	check("DELETE", regPath, `{"revision":1}`, 409)
	if g.pool.Status().Workers[0].RunnerRevision <= 3 {
		t.Fatal("registration sequence reused")
	}
}

func TestRegistrationRollback(t *testing.T) {
	g, h := editableRunner(t, filepath.Join(t.TempDir(), "db"))
	if call(h, "PUT", drainHome, "ADMIN", `{"draining":true}`).Code != 204 {
		t.Fatal("drain")
	}
	old := g.reverse[auth.Key(os.Getenv("SECRET"))]
	g.db.Close()
	w := call(h, "PUT", regPath, "ADMIN", `{"revision":1,"rotate_token":true,"models":["sol"]}`)
	if w.Code != 503 || strings.Contains(w.Body.String(), "token") || old.lifetime.Err() != nil || !slices.Equal(g.pool.Models("s"), []string{"luna"}) || g.pool.Status().Workers[0].RunnerRevision != 1 {
		t.Fatal("failed commit affected published state")
	}
}

func TestRotationDisconnectsAndReverifies(t *testing.T) {
	g, h := editableRunner(t, filepath.Join(t.TempDir(), "db"))
	server := httptest.NewServer(h)
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	id := worker.Identity{ID: "home", Seat: "s", Model: "luna"}
	connect := func(key string) {
		t.Helper()
		go tunnel.Connect(ctx, server.URL, id.ID, key, worker.Handler(id, key, stub{}))
		for !g.pool.Status().Workers[0].Online {
			if ctx.Err() != nil {
				t.Fatal("registration never reached online")
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	connect(os.Getenv("SECRET"))
	if call(h, "PUT", drainHome, "ADMIN", `{"draining":true}`).Code != 204 {
		t.Fatal("drain")
	}
	out := call(h, "PUT", regPath, "ADMIN", `{"revision":1,"rotate_token":true}`)
	var next struct{ Token string }
	if out.Code != 200 || json.Unmarshal(out.Body.Bytes(), &next) != nil || next.Token == "" || g.pool.Status().Workers[0].Online {
		t.Fatal("old health carried over")
	}
	connect(next.Token)
	if !g.pool.Status().Workers[0].Draining {
		t.Fatal("unintended resume")
	}
	if call(h, "PUT", drainHome, "ADMIN", `{"draining":false}`).Code != 204 {
		t.Fatal("resume")
	}
	newKey(t, h, "ONE", `"models":["luna"]`)
	res := call(h, "POST", "/v1/responses", "ONE", `{"model":"luna","input":"ok"}`)
	if res.Code != 200 {
		t.Fatalf("new endpoint returned %d", res.Code)
	}
}

func TestAntigravityToolRegistration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agy.db")
	tokens(t)
	g, h := loadDB(t, path)
	if call(h, "POST", "/admin/api/seats", "ADMIN", `{"id":"s","capacity":1}`).Code != 201 {
		t.Fatal("seat")
	}
	payload := `{"id":"home","seat":"s","kind":"runner","provider":"antigravity","protocol":"responses","connection":"reverse","model":"gemini-low","secret":"` + os.Getenv("SECRET") + `"}`
	if call(h, "POST", "/admin/api/backends", "ADMIN", payload).Code != 201 {
		t.Fatal("runner")
	}
	const enable = `{"revision":1,"antigravity_mcp":true}`
	if call(h, "PUT", regPath, "ADMIN", enable).Code != 409 || call(h, "PUT", drainHome, "ADMIN", `{"draining":true}`).Code != 204 || call(h, "PUT", regPath, "ADMIN", enable).Code != 200 {
		t.Fatal("must drain before enabling")
	}
	if err := g.db.Close(); err != nil {
		t.Fatal(err)
	}
	g, h = loadDB(t, path)
	w := g.pool.Status().Workers[0]
	if !w.AntigravityMCP || w.RunnerRevision != 2 || !w.Draining || w.Online {
		t.Fatalf("new identity not persisted: mcp=%t rev=%d drain=%t online=%t", w.AntigravityMCP, w.RunnerRevision, w.Draining, w.Online)
	}
	if call(h, "PUT", regPath, "ADMIN", enable).Code != 409 || call(h, "PUT", regPath, "ADMIN", `{"revision":2,"antigravity_mcp":false}`).Code != 200 || g.pool.Status().Workers[0].AntigravityMCP {
		t.Fatal("failed to roll back")
	}
}
