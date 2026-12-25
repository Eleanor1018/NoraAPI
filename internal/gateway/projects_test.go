package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newProject(t *testing.T, h http.Handler, name string) string {
	t.Helper()
	out := call(h, "POST", "/admin/api/projects", "ADMIN", fmt.Sprintf(`{"seat":"s","name":%q}`, name))
	var p project
	if out.Code != 201 || json.Unmarshal(out.Body.Bytes(), &p) != nil || p.ID == "" || p.Seat != "s" || p.Name != name {
		t.Fatalf("create project: %d", out.Code)
	}
	return p.ID
}

func newKey(t *testing.T, h http.Handler, env, options string) string {
	t.Helper()
	body := fmt.Sprintf(`{"seat":"s","name":%q,%s}`, env, options)
	out := call(h, "POST", "/admin/api/keys", "ADMIN", body)
	var k struct{ Key, ID string }
	if out.Code != 201 || json.Unmarshal(out.Body.Bytes(), &k) != nil || k.Key == "" || k.ID == "" {
		t.Fatalf("issue key: %d", out.Code)
	}
	t.Setenv(env, k.Key)
	return k.ID
}

func TestProjectLifecycle(t *testing.T) {
	tokens(t)
	path := filepath.Join(t.TempDir(), "state.db")
	g, h := loadDB(t, path)
	check := func(method, suffix, body string, code int) {
		t.Helper()
		if got := call(h, method, "/admin/api/"+suffix, "ADMIN", body).Code; got != code {
			t.Fatalf("%s %s: got %d, want %d", method, suffix, got, code)
		}
	}
	check("POST", "projects", `{"seat":"s","name":"test"}`, 404)
	check("POST", "seats", `{"id":"s","capacity":2}`, 201)
	check("POST", "seats", `{"id":"x","capacity":2}`, 201)
	check("POST", "projects", `{"seat":"s","name":"  "}`, 400)
	id := newProject(t, h, "工具")
	check("POST", "projects", `{"seat":"s","name":" 工具 "}`, 409)
	check("POST", "projects", `{"seat":"x","name":"工具"}`, 201)
	check("PUT", "projects/"+id, `{"seat":"x"}`, 400)
	check("PUT", "projects/"+id, `{"name":"本机工具"}`, 204)
	check("POST", "keys", `{"seat":"x","name":"test","project":"`+id+`"}`, 404)
	check("POST", "keys", `{"seat":"s","name":"test","project":"absent"}`, 404)
	newKey(t, h, "FIRST", `"project":"`+id+`"`)
	newKey(t, h, "OTHER", `"project":""`)
	if call(h, "PUT", "/admin/api/projects/"+id, "FIRST", `{"paused":true}`).Code != 401 {
		t.Fatal("client key authorized for project management")
	}
	check("PUT", "projects/"+id, `{"paused":true}`, 204)
	check("POST", "keys", `{"seat":"s","name":"test","project":"`+id+`"}`, 409)
	g.db.Close()
	g, h = loadDB(t, path)
	status := call(h, "GET", "/admin/api/status", "ADMIN", "").Body.String()
	if strings.Contains(status, os.Getenv("FIRST")) || !strings.Contains(status, "本机工具") || !strings.Contains(status, `"project":"`+id+`"`) {
		t.Fatal("project metadata or redaction after restart")
	}
	if call(h, "GET", "/v1/models", "FIRST", "").Code != 401 || call(h, "GET", "/v1/models", "OTHER", "").Code != 200 {
		t.Fatal("pause not isolated")
	}
	check("PUT", "projects/"+id, `{"paused":false}`, 204)
	g.db.Close()
	check("PUT", "projects/"+id, `{"paused":true}`, 503)
	if call(h, "GET", "/v1/models", "FIRST", "").Code != 200 {
		t.Fatal("failed write changed live permissions")
	}
}
