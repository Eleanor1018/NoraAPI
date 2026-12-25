package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"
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
		{"CLI", "/v1beta/models", "", 200, `"models":[]`},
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
