package gateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/store"
)

const bootstrap = `{"admin_env":"ADMIN","queue_limit":16,"wait_seconds":2}`

func loadDB(t *testing.T, path string) (*Gateway, http.Handler) {
	t.Helper()
	db, data, err := store.Open(t.Context(), path, "", strings.Repeat("cd", 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	g, err := LoadState(strings.NewReader(bootstrap), db, data)
	if err != nil {
		t.Fatal(err)
	}
	return g, g.Handler(nil)
}

func TestIssueRevokeRestart(t *testing.T) {
	tokens(t)
	path := filepath.Join(t.TempDir(), "state.db")
	g, h := loadDB(t, path)
	const admin = "/admin/api/"
	const seat = `{"id":"a","capacity":3}`
	const key = `{"seat":"a","name":"个人电脑"}`
	if call(h, "POST", admin+"seats", "KEY", seat).Code != 401 || call(h, "POST", admin+"seats", "ADMIN", seat).Code != 201 || call(h, "POST", admin+"seats", "ADMIN", seat).Code != 409 {
		t.Fatal("seat creation or isolation")
	}
	if call(h, "POST", admin+"keys", "ADMIN", `{"seat":"missing","name":"test"}`).Code != 404 {
		t.Fatal("issued for missing seat")
	}
	var id string
	for _, name := range []string{"FIRST", "SECOND"} {
		out := call(h, "POST", admin+"keys", "ADMIN", key)
		var k struct{ Key, ID string }
		if out.Code != 201 || out.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(out.Body.Bytes(), &k) != nil || k.ID == "" || !strings.HasPrefix(k.Key, "nora_") {
			t.Fatal("invalid issuance")
		}
		if name == "FIRST" {
			id = k.ID
		}
		t.Setenv(name, k.Key)
		if call(h, "GET", "/v1/models", name, "").Code != 200 || call(h, "GET", admin+"status", name, "").Code != 401 {
			t.Fatal("client/admin credential mixup")
		}
		if strings.Contains(call(h, "GET", admin+"status", "ADMIN", "").Body.String(), k.Key) {
			t.Fatal("platform credential leaked")
		}
	}
	g.db.Close()
	g, h = loadDB(t, path)
	if call(h, "GET", "/v1/models", "FIRST", "").Code != 200 {
		t.Fatal("lost active key")
	}
	for range 2 {
		if call(h, "DELETE", admin+"keys/"+id, "ADMIN", "").Code != 204 {
			t.Fatal("revoke failed")
		}
	}
	g.db.Close()
	_, h = loadDB(t, path)
	if call(h, "GET", "/v1/models", "FIRST", "").Code != 401 || call(h, "GET", "/v1/models", "SECOND", "").Code != 200 {
		t.Fatal("revocation lost or affected sibling")
	}
	raw, _ := os.ReadFile(path)
	if bytes.Contains(raw, []byte(os.Getenv("FIRST"))) {
		t.Fatal("secret persisted")
	}
}

func TestProvisionBackendRestartAndRollback(t *testing.T) {
	tokens(t)
	path := filepath.Join(t.TempDir(), "state.db")
	g, h := loadDB(t, path)
	if call(h, "POST", "/admin/api/seats", "ADMIN", `{"id":"s","capacity":2}`).Code != 201 {
		t.Fatal("seat")
	}
	result := call(h, "POST", "/admin/api/keys", "ADMIN", `{"seat":"s","name":"client"}`)
	var k struct{ Key string }
	if json.Unmarshal(result.Body.Bytes(), &k) != nil {
		t.Fatal("key")
	}
	t.Setenv("CLIENT", k.Key)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer private-vendor-key" {
			t.Error("credential mismatch")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"output":"ok"}`))
	}))
	defer up.Close()
	b := strings.Replace(fmt.Sprintf(apiEntry, up.URL), `"secret_env":"UPSTREAM"`, `"secret":"private-vendor-key"`, 1)
	add := func(payload string) int { return call(h, "POST", "/admin/api/backends", "ADMIN", payload).Code }
	if add(strings.Replace(b, `"secret":`, `"secret_env":"ADMIN","secret":`, 1)) != 400 || add(b) != 201 || add(b) != 409 {
		t.Fatal("backend admission")
	}
	run := func() int { return call(h, "POST", "/v1/responses", "CLIENT", `{"model":"paid","input":"test"}`).Code }
	if run() != 200 {
		t.Fatal("no hot route")
	}
	const drain = "/admin/api/workers/direct/drain"
	if call(h, "PUT", drain, "ADMIN", `{"draining":true}`).Code != 204 {
		t.Fatal("drain")
	}
	g.db.Close()
	g, h = loadDB(t, path)
	if run() != 503 {
		t.Fatal("drain did not survive restart")
	}
	if call(h, "PUT", drain, "ADMIN", `{"draining":false}`).Code != 204 || run() != 200 {
		t.Fatal("restored target unusable")
	}
	g.db.Close()
	if call(h, "PUT", drain, "ADMIN", `{"draining":true}`).Code != 503 || run() != 200 {
		t.Fatal("failed store write changed live route")
	}
	raw, _ := os.ReadFile(path)
	if bytes.Contains(raw, []byte("private-vendor-key")) || strings.Contains(call(h, "GET", "/admin/api/status", "ADMIN", "").Body.String(), "private-vendor-key") {
		t.Fatal("leaked upstream secret")
	}
}

func TestResizeManagedSeat(t *testing.T) {
	tokens(t)
	path := filepath.Join(t.TempDir(), "state.db")
	g, h := loadDB(t, path)
	const base = "/admin/api/seats"
	const resize = base + "/a/capacity"
	const increase = `{"expected_capacity":1,"capacity":2}`
	if call(h, "POST", base, "ADMIN", `{"id":"a","capacity":1}`).Code != 201 {
		t.Fatal("seat")
	}
	for _, tc := range []struct {
		path, token, input string
		want               int
	}{
		{resize, "KEY", increase, 401}, {base + "/b/capacity", "ADMIN", increase, 404},
		{resize, "ADMIN", `{"capacity":2}`, 400}, {resize, "ADMIN", `{"expected_capacity":1,"capacity":65537}`, 400},
		{resize, "ADMIN", increase, 204}, {resize, "ADMIN", increase, 409},
	} {
		if got := call(h, "PUT", tc.path, tc.token, tc.input).Code; got != tc.want {
			t.Fatalf("got %d, want %d", got, tc.want)
		}
	}
	if err := g.db.Close(); err != nil {
		t.Fatal(err)
	}
	g, h = loadDB(t, path)
	if a := g.pool.Status().Seats[0]; a.Capacity != 2 || !a.Managed {
		t.Fatalf("not persisted %+v", a)
	}
	if call(h, "PUT", resize, "ADMIN", `{"expected_capacity":2,"capacity":1}`).Code != 204 || g.pool.Status().Seats[0].Capacity != 1 {
		t.Fatal("shrink")
	}
	if err := g.db.Close(); err != nil {
		t.Fatal(err)
	}
	if call(h, "PUT", resize, "ADMIN", increase).Code != 503 || g.pool.Status().Seats[0].Capacity != 1 || g.state.Seats[0].Capacity != 1 {
		t.Fatal("uncommitted resize")
	}
}
