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

	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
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
			out, stderr, err := runNativeClient(t, tc.client, tc.model, srv.URL, issued.Key, t.TempDir(), "--tools", "")
			if err != nil || hits.Load() != 1 || strings.TrimSpace(out) != "NORA_NATIVE_OK" {
				t.Fatalf("cli=%v upstream=%d stdout=%.600q stderr=%.700q", err, hits.Load(), out, stderr)
			}
		})
	}
}

type bridgeReadRunner struct {
	call   turn.Call
	marker string
	sent   atomic.Bool
}

func (r *bridgeReadRunner) Run(ctx context.Context, req turn.Request, emit turn.Emit) error {
	if !r.sent.Swap(true) {
		return emit(turn.Event{Call: &r.call})
	}
	for _, raw := range req.Input {
		var result struct {
			Type, Output string
			ID           string `json:"call_id"`
		}
		if json.Unmarshal(raw, &result) == nil && result.Type == "function_call_output" &&
			result.ID == r.call.ID && strings.Contains(result.Output, r.marker) {
			// Exercise both a heartbeat and a text delta after local execution.
			return (usageRunner{}).Run(ctx, req, emit)
		}
	}
	return turn.ErrInvalid
}

// TestOfflineBridgeCLI uses real native clients but a synthetic Codex worker.
func TestOfflineBridgeCLI(t *testing.T) {
	if runtime.GOOS != "darwin" || os.Getenv("NORA_BRIDGE_TEST") != "1" {
		t.Skip("opt in with NORA_BRIDGE_TEST=1 on macOS")
	}
	const model = "gpt-5.6-luna"
	for _, tc := range []struct{ client, protocol, tool, field string }{
		{"agy", "gemini", "read_file", "Path"}, {"claude", "anthropic", "Read", "file_path"},
	} {
		t.Run(tc.client, func(t *testing.T) {
			tokens(t)
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			marker := rand.Text()
			file := filepath.Join(dir, "sample.txt")
			if err := os.WriteFile(file, []byte(marker), 0600); err != nil {
				t.Fatal(err)
			}
			args, _ := json.Marshal(map[string]string{tc.field: file})
			runner := &bridgeReadRunner{call: turn.Call{ID: "toolu_offline", Name: tc.tool, Arguments: string(args)}, marker: marker}
			id := worker.Identity{ID: "pod", Seat: "s", Model: model, Provider: "codex"}
			pod := httptest.NewServer(worker.Handler(id, os.Getenv("SECRET"), runner))
			defer pod.Close()
			cfg := strings.NewReplacer("http://localhost:9000", pod.URL, `"model":"model"`, `"model":"`+model+`"`).Replace(config)
			g, err := Load(strings.NewReader(cfg))
			if err != nil {
				t.Fatal(err)
			}
			g.pool.Observe("pod", true)
			h := g.Handler(nil)
			srv := httptest.NewServer(h)
			defer srv.Close()

			out, stderr, err := runNativeClient(t, tc.client, model, srv.URL, os.Getenv("KEY"), dir, "--effort", "low")
			page := requestLog(t, h, "", "private-output", marker, os.Getenv("KEY"))
			if err != nil || strings.TrimSpace(out) != "private-output" || page.Summary.Completed != 2 || len(page.Items) != 2 {
				t.Fatalf("cli=%v stdout=%.600q stderr=%.700q requests=%+v", err, out, stderr, page.Items)
			}
			for _, r := range page.Items {
				if r.Protocol != tc.protocol || r.Provider != "codex" || !r.Stream || r.Model != model {
					t.Fatalf("unexpected route: %+v", r)
				}
			}
		})
	}
}

func runNativeClient(t *testing.T, client, model, origin, key, dir string, claudeFlags ...string) (string, string, error) {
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
	// These standalone binaries need no other files under the real home.
	if client != "gemini" {
		realHome, err := os.UserHomeDir()
		if err != nil {
			t.Fatal(err)
		}
		path, err = filepath.EvalSymlinks(path)
		if err != nil {
			t.Fatal(err)
		}
		profile += fmt.Sprintf(`(deny file-read-data file-write* (subpath %q))(allow file-read-data (literal %q))`, realHome, path)
	}
	args := []string{"-p", "Hello"}
	if client != "agy" {
		args = append(args, "--model", model, "--output-format", "text")
	}
	if client == "claude" {
		env = append(env, "CLAUDE_CONFIG_DIR="+home+"/.claude", "ANTHROPIC_BASE_URL="+origin, "ANTHROPIC_API_KEY="+key, "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1")
		args = append(args, "--bare", "--strict-mcp-config", "--disable-slash-commands", "--permission-mode", "dontAsk", "--no-session-persistence")
		args = append(args, claudeFlags...)
	} else if client == "agy" {
		// Even --no-server starts an ephemeral loopback listener.
		profile += `(allow network-bind network-inbound (local tcp "localhost:*"))`
		settings := filepath.Join(home, ".gemini", "antigravity-cli")
		if err := os.MkdirAll(settings, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(settings, "settings.json"), []byte(`{"modelProvider":"gemini"}`), 0600); err != nil {
			t.Fatal(err)
		}
		env = append(env, "GOOGLE_GEMINI_BASE_URL="+origin, "GEMINI_API_KEY="+key)
		args = append(args, "--no-server", "--model", "gemini-api://"+model, "--disable-slash-commands")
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
	cmd := exec.CommandContext(ctx, "/usr/bin/sandbox-exec", append([]string{"-p", profile, path}, args...)...)
	cmd.Dir = dir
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
