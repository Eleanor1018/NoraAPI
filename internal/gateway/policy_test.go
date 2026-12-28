package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/auth"
)

func TestKeyModelIntersectionAcrossProtocols(t *testing.T) {
	tokens(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1beta/models/google-model:generateContent" {
			t.Error("denied model reached upstream")
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"candidates":[]}`)
	}))
	defer up.Close()
	g, err := Load(strings.NewReader(config))
	if err != nil {
		t.Fatal(err)
	}
	h := g.Handler(nil)
	for _, v := range []struct{ name, protocol, prefix, physical string }{
		{"claude", "anthropic", "v1", "anthropic-model"},
		{"gemini", "gemini", "v1beta", "google-model"},
		{"chat", "chat_completions", "v1", "chat-model"},
	} {
		body := fmt.Sprintf(`{"kind":"api","seat":"s","id":"%[1]s","provider":"%[1]s","protocol":"%[2]s","model":"%[1]s","upstream_model":"%[3]s","base_url":"%[4]s/%[5]s","secret":"%[1]s-only","capacity":1}`, v.name, v.protocol, v.physical, up.URL, v.prefix)
		if call(h, "POST", "/admin/api/backends", "ADMIN", body).Code != 201 {
			t.Fatal("register", v.name)
		}
	}
	for _, options := range []string{
		`"max_concurrency":-1`, `"max_concurrency":65537`, `"rpm":-1`, `"rpm":10000001`,
		`"models":[]`, `"models":["gemini","gemini"]`, `"models":["google-model"]`,
		`"models":["missing"]`, `"models":["model"],"all_models":true`,
		`"expires_at":"2024-01-01T00:00:00Z"`, `"expires_at":"9999-01-01T00:00:00+24:00"`,
	} {
		if got := call(h, "POST", "/admin/api/keys", "ADMIN", `{"seat":"s","name":"test",`+options+`}`).Code; got != 400 {
			t.Fatalf("accepted %s: %d", options, got)
		}
	}
	newKey(t, h, "GEM", `"models":["gemini"],"expires_at":"2099-01-01T00:00:00Z"`)
	newKey(t, h, "CLI", `"models":["model"]`)
	data, err := g.state.encode()
	if err != nil || strings.Contains(string(data), os.Getenv("GEM")) {
		t.Fatal("policy serialization")
	}
	g, err = LoadState(strings.NewReader(config), nil, data)
	if err != nil {
		t.Fatal(err)
	}
	h = g.Handler(nil)
	for _, tc := range []struct {
		key, path, body string
		code            int
		want            string
	}{
		{"KEY", "/v1/models", "", 200, "chat"},
		{"GEM", "/v1/models", "", 200, `"id":"gemini"`},
		{"GEM", "/v1beta/models", "", 200, "models/gemini"},
		{"CLI", "/v1beta/models", "", 200, `"name":"models/model"`},
		{"GEM", "/v1beta/models/model:generateContent", "{}", 404, "NOT_FOUND"},
		{"GEM", "/v1/messages", `{"model":"model"}`, 404, "not_found_error"},
		{"CLI", "/v1/messages/count_tokens", `{"model":"model"}`, 404, "not_found_error"},
		{"GEM", "/v1/responses", `{"model":"model"}`, 404, ""},
		{"GEM", "/v1/chat/completions", `{"model":"chat"}`, 404, ""},
		{"GEM", "/v1/messages", `{"model":"claude"}`, 404, "not_found_error"},
		{"GEM", "/v1/messages/count_tokens", `{"model":"claude"}`, 404, "not_found_error"},
		{"CLI", "/v1beta/models/gemini:generateContent", "{}", 404, "NOT_FOUND"},
		{"CLI", "/v1/models/gemini:streamGenerateContent?alt=sse", "{}", 404, "NOT_FOUND"},
		{"GEM", "/v1beta/models/gemini:generateContent", "{}", 200, "candidates"},
	} {
		method := "POST"
		if tc.body == "" {
			method = "GET"
		}
		out := call(h, method, tc.path, tc.key, tc.body)
		if out.Code != tc.code || !strings.Contains(out.Body.String(), tc.want) {
			t.Errorf("%s %s got %d, want %d", tc.key, tc.path, out.Code, tc.code)
		}
		if tc.key == "GEM" && tc.path == "/v1/models" {
			var result struct{ Data []struct{ ID string } }
			if json.Unmarshal(out.Body.Bytes(), &result) != nil || len(result.Data) != 1 {
				t.Fatal("extra model visible")
			}
		}
	}
}

func TestQueuedCredentialRecheckedBeforeDispatch(t *testing.T) {
	for _, action := range []string{"expiry", "revoke", "pause"} {
		t.Run(action, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				tokens(t)
				g, err := Load(strings.NewReader(config))
				if err != nil {
					t.Fatal(err)
				}
				h := g.Handler(nil)
				g.pool.Observe("pod", true)
				project := newProject(t, h, "定时任务")
				expiry := time.Now().Add(time.Second).Format(time.RFC3339)
				id := newKey(t, h, "CLIENT", fmt.Sprintf(`"project":%q,"expires_at":%q`, project, expiry))
				done := make(chan int, 1)
				err = g.pool.Run(t.Context(), "s", "model", "", func(string) error {
					go func() {
						done <- call(h, "POST", "/v1/responses", "CLIENT", `{"model":"model","input":"private"}`).Code
					}()
					synctest.Wait()
					if g.pool.Status().Queued != 1 {
						t.Fatal("not queued")
					}
					switch action {
					case "expiry":
						time.Sleep(time.Second)
					case "revoke":
						if call(h, "DELETE", "/admin/api/keys/"+id, "ADMIN", "").Code != 204 {
							t.Fatal("revoke")
						}
					case "pause":
						if call(h, "PUT", "/admin/api/projects/"+project, "ADMIN", `{"paused":true}`).Code != 204 {
							t.Fatal("pause")
						}
					}
					return nil
				})
				if err != nil || <-done != 401 {
					t.Fatal("dispatched stale authorization")
				}
				for _, path := range []string{"/v1/models", "/v1beta/models"} {
					if call(h, "GET", path, "CLIENT", "").Code != 401 {
						t.Error("listed models for inactive key")
					}
				}
			})
		})
	}
}

func TestLegacyKeyAndRetiredModelRestore(t *testing.T) {
	tokens(t)
	t.Setenv("LEGACY", strings.Repeat("legacy", 8))
	digest, _ := json.Marshal(auth.Key(os.Getenv("LEGACY")))
	// Before projects, a persisted key had no policy fields or project map.
	legacy := []byte(`{"Keys":[{"id":"k-old","name":"工作站","seat":"s","created_at":"2025-02-01T00:00:00Z","revoked":false,"Digest":` + string(digest) + `}]}`)
	g, err := LoadState(strings.NewReader(config), nil, legacy)
	if err != nil {
		t.Fatal(err)
	}
	h := g.Handler(nil)
	if !strings.Contains(call(h, "GET", "/v1/models", "LEGACY", "").Body.String(), `"id":"model"`) {
		t.Fatal("lost legacy seat permissions")
	}
	body := `{"models":["model"],"rpm":10,"max_concurrency":2,"expires_at":"2099-01-01T00:00:00Z"}`
	if call(h, "PUT", "/admin/api/keys/k-old", "ADMIN", body).Code != 204 {
		t.Fatal("upgrade policy")
	}
	data, err := g.state.encode()
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(config, `"model":"model"`, `"model":"other"`, 1)
	g, err = LoadState(strings.NewReader(changed), nil, data)
	if err != nil {
		t.Fatal(err)
	}
	h = g.Handler(nil)
	if !strings.Contains(call(h, "GET", "/v1/models", "LEGACY", "").Body.String(), `"data":[]`) ||
		!strings.Contains(call(h, "GET", "/v1/models", "KEY", "").Body.String(), `"id":"other"`) {
		t.Fatal("a withdrawn grant widened on restart or restricted the static key")
	}
	k := g.keys[auth.Key(os.Getenv("LEGACY"))]
	if k.MaxConcurrency != 2 || k.RPM != 10 || k.ExpiresAt == nil || k.active != 0 || k.limiter != nil {
		t.Fatal("policy lost or transient counters restored")
	}
}

func TestEditRetiredModelGrants(t *testing.T) {
	tokens(t)
	g, err := Load(strings.NewReader(config))
	if err != nil {
		t.Fatal(err)
	}
	h := g.Handler(nil)
	scoped := newKey(t, h, "SCOPED", `"models":["model"]`)
	seat := newKey(t, h, "SEAT", `"all_models":true`)
	data, err := g.state.encode()
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(config, `"model":"model"`, `"model":"other"`, 1)
	g, err = LoadState(strings.NewReader(changed), nil, data)
	if err != nil {
		t.Fatal(err)
	}
	h = g.Handler(nil)
	edit := func(id, models string, want int) {
		t.Helper()
		if got := call(h, "PUT", "/admin/api/keys/"+id, "ADMIN", `{"models":`+models+`}`).Code; got != want {
			t.Fatalf("edit %s: got %d, want %d", models, got, want)
		}
	}
	edit(seat, `["model","other"]`, 400)
	edit(scoped, `["model","missing"]`, 400)
	edit(scoped, `["other","model"]`, 204)
	edit(scoped, `["model"]`, 204)
	if !strings.Contains(call(h, "GET", "/v1/models", "SCOPED", "").Body.String(), `"data":[]`) {
		t.Fatal("retained grant exposed a withdrawn model or expanded to the seat")
	}
	edit(scoped, `["other"]`, 204)
	edit(scoped, `["model","other"]`, 400)
}

func TestPolicyWriteFailureKeepsPermissions(t *testing.T) {
	tokens(t)
	g, h := loadDB(t, filepath.Join(t.TempDir(), "policy.db"))
	if call(h, "POST", "/admin/api/seats", "ADMIN", `{"id":"s","capacity":2}`).Code != 201 {
		t.Fatal("seat")
	}
	id := newKey(t, h, "ONE", `"max_concurrency":1,"rpm":5`)
	g.db.Close()
	if call(h, "PUT", "/admin/api/keys/"+id, "ADMIN", `{"max_concurrency":3,"rpm":0}`).Code != 503 {
		t.Fatal("storage failure hidden")
	}
	k := g.keys[auth.Key(os.Getenv("ONE"))]
	if k.MaxConcurrency != 1 || k.RPM != 5 || g.state.Keys[0].RPM != 5 {
		t.Fatal("published uncommitted policy")
	}
}
