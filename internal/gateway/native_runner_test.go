package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/textcli"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

// Exercise the other side of the gateway with real CLI processes. Only this
// sandboxed fixture can substitute a vendor endpoint for a text Runner.
func TestOfflineNativeRunners(t *testing.T) {
	if runtime.GOOS != "darwin" || os.Getenv("NORA_NATIVE_TEST") != "1" {
		t.Skip("opt in with NORA_NATIVE_TEST=1 on macOS")
	}
	for _, v := range []struct{ provider, model, base, header, stream string }{
		{"claude", "claude-sonnet-4-6", "ANTHROPIC_BASE_URL", "X-Api-Key", claudeStream},
		{"gemini", "gemini-2.5-flash", "GOOGLE_GEMINI_BASE_URL", "X-Goog-Api-Key", geminiStream},
	} {
		t.Run(v.provider, func(t *testing.T) {
			const key = "fake-vendor-secret"
			var hits atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
				if err != nil || r.Method != "POST" || !strings.Contains(string(raw), "SYNTHETIC-PROMPT") || r.Header.Get(v.header) != key {
					t.Errorf("unexpected upstream request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(400)
					return
				}
				hits.Add(1)
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, v.stream)
			}))
			defer upstream.Close()
			path := os.Getenv("NORA_" + strings.ToUpper(v.provider) + "_BIN")
			if path == "" {
				path = v.provider
			}
			binary, err := exec.LookPath(path)
			if err != nil {
				t.Fatal(err)
			}
			binary, err = filepath.Abs(binary)
			if err != nil {
				t.Fatal(err)
			}
			profile := fmt.Sprintf(`(version 1)(allow default)(deny network*)(allow network-outbound (remote tcp "localhost:%s"))`, strings.TrimPrefix(upstream.URL, "http://127.0.0.1:"))
			script := fmt.Sprintf("#!/bin/sh\nexport %s=%q\nexec /usr/bin/sandbox-exec -p '%s' %q \"$@\"\n", v.base, upstream.URL, profile, binary)
			wrapper := filepath.Join(t.TempDir(), "cli")
			if err = os.WriteFile(wrapper, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			runner := textcli.Runner{Provider: v.provider, Binary: wrapper, Key: key}
			ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
			defer cancel()
			if err := runner.Verify(ctx); err != nil {
				t.Fatal("verify", err)
			}
			tokens(t)
			id := worker.Identity{ID: "pod", Seat: "s", Model: v.model, Provider: v.provider}
			srv := httptest.NewServer(worker.Handler(id, os.Getenv("SECRET"), runner))
			defer srv.Close()
			g, err := Load(strings.NewReader(bootstrap))
			if err != nil {
				t.Fatal(err)
			}
			h := g.Handler(nil)
			g.Monitor(ctx)
			if call(h, "POST", "/admin/api/seats", "ADMIN", `{"id":"s","capacity":1}`).Code != 201 {
				t.Fatal("seat creation")
			}
			payload := fmt.Sprintf(`{"id":"pod","seat":"s","model":"%s","kind":"runner","provider":"%s","protocol":"responses","connection":"http","url":"%s","secret":"%s"}`, v.model, v.provider, srv.URL, os.Getenv("SECRET"))
			if call(h, "POST", "/admin/api/backends", "ADMIN", payload).Code != 201 {
				t.Fatal("runner creation")
			}
			issued := call(h, "POST", "/admin/api/keys", "ADMIN", `{"seat":"s","name":"test"}`)
			var issuedKey struct{ Key string }
			if issued.Code != 201 || json.Unmarshal(issued.Body.Bytes(), &issuedKey) != nil || issuedKey.Key == "" {
				t.Fatal("key issuance")
			}
			t.Setenv("CLIENT", issuedKey.Key)
			for !g.pool.Status().Workers[0].Healthy {
				select {
				case <-ctx.Done():
					t.Fatal("new runner did not become healthy")
				case <-time.After(10 * time.Millisecond):
				}
			}
			answer := call(h, "POST", "/v1/responses", "CLIENT", fmt.Sprintf(`{"model":"%s","input":"SYNTHETIC-PROMPT","stream":true}`, v.model))
			if answer.Code != 200 || hits.Load() != 1 || !strings.Contains(answer.Body.String(), "NORA_NATIVE_OK") || !strings.Contains(answer.Body.String(), "response.completed") {
				t.Fatalf("gateway=%d upstream=%d missing complete stream", answer.Code, hits.Load())
			}
			page := requestLog(t, h, "?request_id="+answer.Header().Get("X-Request-ID"), "SYNTHETIC-PROMPT", "NORA_NATIVE_OK", issuedKey.Key)
			if len(page.Items) != 1 || page.Summary.Completed != 1 || page.Items[0].Provider != v.provider || page.Items[0].FirstMS == nil {
				t.Fatal("missing completed runner trace")
			}
			if s := page.Summary; s.KnownUsage != 1 || s.InputTokens != 2 || s.OutputTokens != 4 || s.TotalTokens != 6 {
				t.Fatalf("native CLI report mismatch: %+v", s)
			}
		})
	}
}
