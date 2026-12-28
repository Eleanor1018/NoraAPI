package gateway

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestSubscriptionRegistrationAndScopedRecovery(t *testing.T) {
	tokens(t)
	db := filepath.Join(t.TempDir(), "gateway.db")
	g, h := loadDB(t, db)
	const admin = "/admin/api/"
	if call(h, "POST", admin+"seats", "ADMIN", `{"id":"s","capacity":2}`).Code != 201 {
		t.Fatal("seat")
	}
	add := func(id, provider, model, mode string, code int) {
		t.Helper()
		raw := fmt.Sprintf(`{"id":%q,"kind":"runner","provider":%q,"seat":"s","auth_mode":%q,"protocol":"responses","connection":"reverse","model":%q,"secret":%q}`, id, provider, mode, model, strings.Repeat(id, 35))
		if got := call(h, "POST", admin+"backends", "ADMIN", raw).Code; got != code {
			t.Fatalf("register %s got %d want %d", id, got, code)
		}
	}
	add("one", "claude", "sonnet", "subscription", 201)
	add("two", "claude", "sonnet", "", 400)
	add("three", "claude", "paid", "api_key", 201)
	add("four", "gemini", "flash", "subscription", 201)
	add("five", "codex", "gpt", "", 201)
	add("six", "codex", "api", "api_key", 400)
	add("seven", "gemini", "bad", "oauth", 400)
	add("eight", "antigravity", "agy", "subscription", 201)
	add("nine", "antigravity", "bad", "api_key", 400)
	add("ten", "antigravity", "flash", "", 400)
	if call(h, "POST", admin+"backends", "ADMIN", `{"id":"direct","kind":"api","provider":"claude","base_url":"https://example.org","auth_mode":"subscription","model":"direct","seat":"s","protocol":"responses","capacity":1,"secret":"paid"}`).Code != 400 {
		t.Fatal("direct subscription")
	}
	if call(h, "POST", admin+"backends", "ADMIN", `{"id":"direct","kind":"api","provider":"antigravity","base_url":"https://example.org","auth_mode":"api_key","model":"direct","seat":"s","protocol":"responses","capacity":1,"secret":"paid"}`).Code != 400 {
		t.Fatal("Antigravity direct API")
	}
	ready := func() {
		listed := true
		for _, w := range g.pool.Status().Workers {
			g.pool.ObserveRunner(w.ID, &account.Snapshot{CheckedAt: 123, Login: account.Verified, Listed: &listed}, true)
		}
	}
	run := func(model string, result, want error) {
		t.Helper()
		if err := g.pool.Run(t.Context(), "s", model, "", func(id string) error { return result }); err != want {
			t.Fatalf("%s got %v want %v", model, err, want)
		}
	}
	ready()
	run("sonnet", turn.ErrQuota, turn.ErrQuota)
	run("sonnet", nil, turn.ErrBusy)
	run("gpt", nil, nil)
	run("paid", nil, nil)
	run("agy", turn.ErrQuota, turn.ErrQuota)
	run("agy", nil, turn.ErrBusy)
	run("flash", turn.ErrQuota, turn.ErrQuota)
	if err := g.persistPause("s"); err != nil {
		t.Fatal(err)
	}
	restart := func() {
		g.db.Close()
		g, h = loadDB(t, db)
		ready()
	}
	restart()
	if got := g.pool.PausedProviders("s"); !slices.Equal(got, []string{"antigravity", "claude", "gemini"}) {
		t.Fatal(got)
	}
	run("sonnet", nil, turn.ErrBusy)
	run("paid", nil, nil)
	resume := func(query string, code int) {
		t.Helper()
		if got := call(h, "POST", admin+"seats/s/resume"+query, "ADMIN", "").Code; got != code {
			t.Fatal(query, got)
		}
	}
	for _, q := range []string{"?provider=", "?provider=wrong", "?provider=claude&provider=gemini", "?prov=gemini"} {
		resume(q, 400)
	}
	resume("?provider=claude", 204)
	restart()
	run("sonnet", nil, nil)
	run("agy", nil, turn.ErrBusy)
	resume("?provider=antigravity", 204)
	run("agy", nil, nil)
	run("flash", nil, turn.ErrBusy)
	run("paid", nil, nil)
	resume("", 204)
	run("flash", nil, nil)
}

func TestLegacyPauseRestoresOnlyCodex(t *testing.T) {
	tokens(t)
	g, err := LoadState(strings.NewReader(config), nil, []byte(`{"Paused":{"s":true,"removed":true}}`))
	if err != nil || !slices.Equal(g.pool.PausedProviders("s"), []string{"codex"}) {
		t.Fatal("legacy pause", err)
	}
}

func TestLegacyWorkerRejectsAmbiguousBilling(t *testing.T) {
	tokens(t)
	for _, field := range []string{`"auth_mode":"api_key"`, `"provider":"claude"`} {
		raw := strings.Replace(config, `"id":"pod"`, `"id":"pod",`+field, 1)
		if _, err := Load(strings.NewReader(raw)); err == nil {
			t.Fatal(field)
		}
	}
}

func TestCodexPauseDowngradeAndReupgrade(t *testing.T) {
	tokens(t)
	s := overlay{PausedProviders: map[string][]string{"s": {"claude", "codex", "gemini"}}}
	for _, paused := range []bool{true, false} {
		if !paused {
			s.PausedProviders["s"] = []string{"claude", "gemini"}
		}
		raw, err := s.encode()
		if err != nil {
			t.Fatal(err)
		}
		var legacy struct{ Paused map[string]bool }
		if json.Unmarshal(raw, &legacy) != nil || legacy.Paused["s"] != paused {
			t.Fatal("lost or stale legacy Codex pause")
		}
		g, err := LoadState(strings.NewReader(config), nil, raw)
		if err != nil || !slices.Equal(g.pool.PausedProviders("s"), s.PausedProviders["s"]) {
			t.Fatal("lost provider pauses", err)
		}
	}
}
