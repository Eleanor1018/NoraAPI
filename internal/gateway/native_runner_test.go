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
	"github.com/Eleanor1018/NoraAPI/internal/turn"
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
			var got strings.Builder
			req := turn.Request{Model: v.model, Input: []json.RawMessage{json.RawMessage(`{"type":"message","role":"user","content":"SYNTHETIC-PROMPT"}`)}}
			err = runner.Run(ctx, req, func(e turn.Event) error { got.WriteString(e.Delta); return nil })
			if err != nil || hits.Load() != 1 || got.String() != "NORA_NATIVE_OK" {
				t.Fatalf("run=%v upstream=%d text=%q", err, hits.Load(), got.String())
			}
		})
	}
}
