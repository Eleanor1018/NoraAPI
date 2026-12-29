package gateway

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/scheduler"
)

func TestSchedulingControl(t *testing.T) {
	tokens(t)
	path := filepath.Join(t.TempDir(), "control.db")
	g, h := loadDB(t, path)
	const url = "/admin/api/workers/one/scheduling"
	put := func(key, body string, want int) {
		t.Helper()
		if got := call(h, "PUT", url, key, body).Code; got != want {
			t.Fatalf("update returned %d, want %d", got, want)
		}
	}
	check := func(want scheduler.Policy) {
		t.Helper()
		var s scheduler.Status
		if json.Unmarshal(call(h, "GET", "/admin/api/status", "ADMIN", "").Body.Bytes(), &s) != nil || len(s.Workers) != 1 || s.Workers[0].Scheduling != want {
			t.Fatal(s.Workers)
		}
	}
	const policy = `{"priority":5,"weight":7,"reserve_percent":10}`
	put("KEY", policy, 401)
	put("ADMIN", policy, 404)
	if call(h, "POST", "/admin/api/seats", "ADMIN", `{"id":"s","capacity":2}`).Code != 201 || call(h, "POST", "/admin/api/backends", "ADMIN", `{"id":"one","seat":"s","kind":"runner","provider":"codex","model":"c","connection":"reverse","protocol":"responses","secret":"synthetic-standalone-runner-secret-abc"}`).Code != 201 {
		t.Fatal("setup")
	}
	check(scheduler.Policy{Weight: 1})
	for _, bad := range []string{`{"weight":1}`, `{"priority":null,"weight":1,"reserve_percent":0}`, `{"priority":-1,"weight":2,"reserve_percent":20}`, `{"priority":1,"weight":2,"reserve_percent":0,"seat":"other"}`} {
		put("ADMIN", bad, 400)
	}
	put("ADMIN", policy, 204)
	want := scheduler.Policy{Priority: 5, Weight: 7, ReservePercent: 10}
	check(want)
	g.db.Close()
	g, h = loadDB(t, path)
	check(want)
	g.db.Close()
	put("ADMIN", `{"priority":0,"weight":1,"reserve_percent":0}`, 503)
	check(want)
	g, h = loadDB(t, path)
	put("ADMIN", `{"priority":0,"weight":1,"reserve_percent":0}`, 204)
	g.db.Close()
	_, h = loadDB(t, path)
	check(scheduler.Policy{Weight: 1})
}
