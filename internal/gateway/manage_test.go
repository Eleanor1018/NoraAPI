package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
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
