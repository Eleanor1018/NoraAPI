package gateway

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestNativeRouting(t *testing.T) {
	tokens(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.URL.RawQuery != "" {
			t.Error("forwarded private headers or untrusted query")
		}
		switch r.URL.Path {
		case "/v1/messages/count_tokens":
			if r.Header.Get("x-api-key") != "claude-only" || r.Header.Get("Anthropic-Beta") != "test-beta" {
				t.Error("Anthropic headers")
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"input_tokens":10}`)
		case "/v1beta/models/google-model:generateContent":
			if r.Header.Get("x-goog-api-key") != "gemini-only" {
				t.Error("Gemini credential")
			}
			w.Header().Set("Retry-After", "9")
			w.WriteHeader(429)
			fmt.Fprint(w, "private-upstream-error")
		default:
			t.Error("unexpected API path", r.URL.Path)
		}
	}))
	defer upstream.Close()
	g, err := Load(strings.NewReader(config))
	if err != nil {
		t.Fatal(err)
	}
	h := g.Handler(nil)
	for _, v := range []struct{ name, protocol, prefix, physical string }{{"claude", "anthropic", "v1", "anthropic-model"}, {"gemini", "gemini", "v1beta", "google-model"}} {
		body := fmt.Sprintf(`{"kind":"api","seat":"s","id":"%[1]s","provider":"%[1]s","protocol":"%[2]s","model":"%[1]s","upstream_model":"%[3]s","base_url":"%[4]s/%[5]s","secret":"%[1]s-only","capacity":1}`, v.name, v.protocol, v.physical, upstream.URL, v.prefix)
		if call(h, "POST", "/admin/api/backends", "ADMIN", body).Code != 201 {
			t.Fatal("native route refused", v.name)
		}
	}
	for _, v := range []struct {
		path, key, body string
		code            int
		want            string
	}{
		{"/v1/messages/count_tokens?key=client", "x-api-key", `{"model":"claude"}`, 200, "input_tokens"},
		{"/v1/messages", "x-api-key", `{"model":"gemini"}`, 404, "not_found_error"},
		{"/v1/messages", "x-goog-api-key", "{}", 401, "authentication_error"},
		{"/v1beta/models", "x-goog-api-key", "", 200, "models/gemini"},
		{"/v1beta/models/gemini:streamGenerateContent", "x-goog-api-key", "{}", 400, "INVALID_ARGUMENT"},
		{"/v1beta/models/gemini:generateContent?key=client", "x-goog-api-key", "{}", 429, "RESOURCE_EXHAUSTED"},
		{"/v1beta/models/gemini:generateContent", "x-api-key", "{}", 401, "UNAUTHENTICATED"},
	} {
		method := "POST"
		if v.body == "" {
			method = "GET"
		}
		r := httptest.NewRequest(method, v.path, strings.NewReader(v.body))
		r.Header.Set(v.key, os.Getenv("KEY"))
		r.Header.Set("Anthropic-Beta", "test-beta")
		r.Header.Set("Cookie", "private")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != v.code || !strings.Contains(w.Body.String(), v.want) || strings.Contains(w.Body.String(), "private") {
			t.Errorf("%s: %d %s", v.path, w.Code, w.Body)
		}
		if v.code == 429 && w.Header().Get("Retry-After") != "9" {
			t.Error("lost retry delay")
		}
		if method == "GET" && strings.Contains(w.Body.String(), "claude") {
			t.Error("non-Gemini model listed")
		}
		r.Header.Set("Authorization", "Bearer "+os.Getenv("KEY"))
		r.Header.Set("x-api-key", os.Getenv("KEY"))
		r.Header.Set("x-goog-api-key", os.Getenv("KEY"))
		w = httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 401 {
			t.Error("conflicting credentials accepted")
		}
	}
}
