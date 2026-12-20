package gateway

import (
	"context"
	"crypto/rand"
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
)

// TestOfflineNativeCLI runs the official clients with clean homes. The macOS
// sandbox only permits outbound connections to this test's gateway listener.
func TestOfflineNativeCLI(t *testing.T) {
	if runtime.GOOS != "darwin" || os.Getenv("NORA_NATIVE_TEST") != "1" {
		t.Skip("opt in with NORA_NATIVE_TEST=1 on macOS")
	}
	for _, tc := range []struct {
		client, protocol, model, version, header, endpoint, stream string
	}{
		{"claude", "anthropic", "claude-sonnet-4-6", "v1", "X-Api-Key", "/v1/messages", claudeStream},
		{"gemini", "gemini", "gemini-2.5-flash", "v1beta", "X-Goog-Api-Key", "/v1beta/models/fixture:streamGenerateContent?alt=sse", geminiStream},
	} {
		t.Run(tc.client, func(t *testing.T) {
			var hits atomic.Int32
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" || r.URL.String() != tc.endpoint || r.Header.Get(tc.header) != "fake-vendor-secret" || r.Header.Get("Authorization") != "" {
					t.Error("unexpected request or authorization at upstream", r.Method, r.URL.Path)
					w.WriteHeader(400)
					return
				}
				var request struct {
					Model  string
					Stream bool
				}
				if json.NewDecoder(r.Body).Decode(&request) != nil || (tc.client == "claude" && (request.Model != "fixture" || !request.Stream)) {
					t.Error("unexpected model or stream")
					w.WriteHeader(400)
					return
				}
				hits.Add(1)
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, tc.stream)
			}))
			defer up.Close()
			t.Setenv("ADMIN", rand.Text()+rand.Text())
			g, err := Load(strings.NewReader(bootstrap))
			if err != nil {
				t.Fatal(err)
			}
			h := g.Handler(nil)
			create := func(resource, body string) []byte {
				t.Helper()
				out := call(h, "POST", "/admin/api/"+resource, "ADMIN", body)
				if out.Code != 201 {
					t.Fatalf("create %s: HTTP %d", resource, out.Code)
				}
				return out.Body.Bytes()
			}
			create("seats", `{"id":"s","capacity":1}`)
			create("backends", fmt.Sprintf(`{
                "id":"b","seat":"s","kind":"api","capacity":1,
                "provider":"%s","protocol":"%s","model":"%s","upstream_model":"fixture",
                "base_url":"%s/%s","secret":"fake-vendor-secret"
            }`, tc.client, tc.protocol, tc.model, up.URL, tc.version))
			var issued struct{ Key string }
			if json.Unmarshal(create("keys", `{"seat":"s","name":"cli"}`), &issued) != nil || issued.Key == "" {
				t.Fatal("missing platform key")
			}
			srv := httptest.NewServer(h)
			defer srv.Close()
			out, stderr, err := runNativeClient(t, tc.client, tc.model, srv.URL, issued.Key)
			if err != nil || hits.Load() != 1 || strings.TrimSpace(out) != "NORA_NATIVE_OK" {
				t.Fatalf("cli=%v upstream=%d stdout=%.600q stderr=%.700q", err, hits.Load(), out, stderr)
			}
		})
	}
}

func runNativeClient(t *testing.T, client, model, origin, key string) (string, string, error) {
	t.Helper()
	binary := os.Getenv("NORA_" + strings.ToUpper(client) + "_BIN")
	if binary == "" {
		binary = client
	}
	path, err := exec.LookPath(binary)
	if err != nil {
		t.Fatal(err)
	}
	path, err = filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}

	home := t.TempDir()
	binPath := "/usr/bin:/bin:/usr/sbin:/sbin"
	if node, err := exec.LookPath("node"); err == nil {
		binPath += ":" + filepath.Dir(node)
	}
	env := []string{"PATH=" + binPath, "HOME=" + home, "TMPDIR=" + home, "LANG=en_US.UTF-8"}
	profile := fmt.Sprintf(`(version 1)(allow default)(deny network*)(allow network-outbound (remote tcp "localhost:%s"))`, strings.TrimPrefix(origin, "http://127.0.0.1:"))
	args := []string{"-p", profile, path, "-p", "Hello", "--model", model, "--output-format", "text"}
	if client == "claude" {
		env = append(env, "CLAUDE_CONFIG_DIR="+home+"/.claude", "ANTHROPIC_BASE_URL="+origin, "ANTHROPIC_API_KEY="+key, "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1")
		args = append(args, "--bare", "--tools", "", "--strict-mcp-config", "--disable-slash-commands", "--permission-mode", "dontAsk", "--no-session-persistence")
	} else {
		// Gemini CLI 0.74 auto-selects "gateway" for a custom URL, but
		// its headless validation requires the API key auth type.
		settings := filepath.Join(home, ".gemini")
		if err := os.Mkdir(settings, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(settings, "settings.json"), []byte(`{"security":{"auth":{"selectedType":"gemini-api-key"}},"general":{"enableAutoUpdate":false}}`), 0600); err != nil {
			t.Fatal(err)
		}
		env = append(env, "GEMINI_CLI_HOME="+home, "GEMINI_CLI_TRUST_WORKSPACE=true", "GOOGLE_GEMINI_BASE_URL="+origin, "GEMINI_API_KEY="+key, "GOOGLE_GENAI_API_VERSION=v1beta")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/sandbox-exec", args...)
	cmd.Dir = t.TempDir()
	cmd.Env = env
	cmd.WaitDelay = 2 * time.Second
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	redact := func(v string) string { return strings.ReplaceAll(v, key, "***") }
	return redact(string(out)), redact(stderr.String()), err
}

const claudeStream = `event: message_start
data: {"type":"message_start","message":{"id":"msg_test","type":"message","role":"assistant","content":[],"model":"claude-sonnet-4-6","stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":2,"output_tokens":1}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"NORA_NATIVE_OK"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":4}}

event: message_stop
data: {"type":"message_stop"}

`

const geminiStream = `data: {"candidates":[{"content":{"role":"model","parts":[{"text":"NORA_NATIVE_OK"}]},"finishReason":"STOP","index":0}],"usageMetadata":{"promptTokenCount":2,"candidatesTokenCount":4,"totalTokenCount":6}}

`
