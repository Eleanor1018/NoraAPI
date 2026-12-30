package codex

import (
	"bytes"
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

	"github.com/Eleanor1018/NoraAPI/internal/gateway"
	"github.com/Eleanor1018/NoraAPI/internal/responses"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

// TestOfflineCLI runs two real Codex processes. The only upstream is a loopback
// fixture. The Runner denies non-loopback network access. The client uses its native read-only sandbox.
func TestOfflineCLI(t *testing.T) {
	if os.Getenv("NORA_OFFLINE_TEST") != "1" {
		t.Skip("opt in with NORA_OFFLINE_TEST=1 on macOS")
	}
	if runtime.GOOS != "darwin" {
		t.Skip("requires macOS sandbox-exec")
	}
	for _, tc := range []struct {
		name                 string
		requireSocket, empty bool
	}{
		{"default", false, false},
		{"websocket", true, false},
		{"empty_http", false, true},
		{"empty_websocket", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) { offlineCLI(t, tc.requireSocket, tc.empty) })
	}
}

func offlineCLI(t *testing.T, requireSocket, empty bool) {
	t.Helper()
	path, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for _, k := range []string{"HOME", "TMPDIR", "CODEX_HOME"} {
		d := filepath.Join(root, k)
		if err := os.Mkdir(d, 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv(k, d)
	}
	safePath := "/usr/bin:/bin:/usr/sbin:/sbin"
	if node, err := exec.LookPath("node"); err == nil {
		safePath += ":" + filepath.Dir(node)
	}
	t.Setenv("PATH", safePath)
	for _, k := range []string{"ADMIN", "PLATFORM", "WORKER"} {
		t.Setenv(k, strings.Repeat(k, 8))
	}
	binary := filepath.Join(root, "codex")
	script := fmt.Sprintf("#!/bin/sh\nexec /usr/bin/sandbox-exec -p '(version 1)(allow default)(deny network*)(allow network-outbound (remote tcp \"localhost:*\"))' %q \"$@\"\n", path)
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	var n atomic.Int32
	const marker = "NORA_LOCAL_TOOL_9261"
	fake := responses.New(func(ctx context.Context, _ string, q turn.Request, emit turn.Emit) error {
		switch n.Add(1) {
		case 1:
			for _, raw := range q.Tools {
				var f tool
				if json.Unmarshal(raw, &f) != nil {
					continue
				}
				if strings.HasPrefix(f.Description, "exec_command ") {
					return emit(turn.Event{Call: &turn.Call{ID: "call_test", Name: f.Name, Arguments: `{"cmd":"cat README.md"}`}})
				}

			}
			t.Error("client exec tool missing from upstream catalog")
		case 2:
			var prompts, calls, results int
			for _, raw := range q.Input {
				prompts += strings.Count(string(raw), "Check the offline local tool fixture.")
				var output struct {
					ID                    string `json:"call_id"`
					Type, Name, Arguments string
					Output                json.RawMessage
				}
				if json.Unmarshal(raw, &output) != nil || output.ID != "call_test" {
					continue
				}
				switch output.Type {
				case "function_call":
					if !strings.HasPrefix(output.Name, "nora_") || output.Arguments != `{"cmd":"cat README.md"}` {
						t.Error("lost original dynamic call")
					}
					calls++
				case "function_call_output":
					if !strings.Contains(string(output.Output), marker) || calls != 1 {
						t.Error("lost or reordered client result")
					}
					results++
				}
			}
			if prompts == 1 && calls == 1 && results == 1 {
				return emit(turn.Event{Delta: "NORA_E2E_OK"})
			}
			t.Errorf("unexpected upstream transcript: prompts=%d calls=%d results=%d", prompts, calls, results)

			return emit(turn.Event{Delta: "missing"})
		case 3, 4, 5, 6:
			// Full history must be sent exactly once. No state may leak from another turn.
			raw, _ := json.Marshal(q.Input)
			text := string(raw)
			if strings.Contains(text, marker) || strings.Count(text, "Remember EGRET") > 1 || strings.Contains(text, "call_test") {
				t.Error("duplicated or cross-session history")
			}
			if strings.Contains(text, "Remember EGRET") {
				return emit(turn.Event{Delta: "EGRET"})
			}
			return emit(turn.Event{Delta: "UNKNOWN"})
		}
		return turn.ErrInvalid
	})
	keys := make(chan string, 8)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" || r.Header.Get("Authorization") != "Bearer offline-placeholder" {
			w.WriteHeader(403)
			return
		}
		body, err := io.ReadAll(r.Body)
		var envelope struct {
			Key string `json:"prompt_cache_key"`
		}
		if err != nil || json.Unmarshal(body, &envelope) != nil {
			t.Error("invalid upstream request")
		}
		keys <- envelope.Key
		r.Body = io.NopCloser(bytes.NewReader(body))
		if empty && n.Load() == 1 {
			// Validate the real local tool result before injecting a paired
			// but empty final message on the simulated upstream wire.
			fake.ServeHTTP(httptest.NewRecorder(), r)
			writeLunaSSE(w, finalMessageEvents("empty"))
			return
		}
		fake.ServeHTTP(w, r)
	}))
	defer upstream.Close()
	cli := Runner{Binary: binary, offlineArgs: []string{
		"-c", `cli_auth_credentials_store="file"`, "-c", `model_provider="fixture"`,
		"-c", `model_providers.fixture.name="Offline"`, "-c", `model_providers.fixture.env_key="OPENAI_API_KEY"`,
		"-c", `model_providers.fixture.wire_api="responses"`, "-c", `model_providers.fixture.base_url="` + upstream.URL + `/v1"`,
	}}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	if err := cli.Verify(ctx); err != nil {
		t.Fatal("runner setup:", err)
	}
	cli = cli.WithReuse()
	defer cli.Close()
	monitored := cli.Monitor(ctx, "gpt-5.4")
	defer monitored.Close()
	if a := monitored.AccountStatus(); !a.Valid() || a.Blocked() {
		t.Fatal("missing or blocked offline snapshot")
	}
	backend := httptest.NewServer(worker.Handler(worker.Identity{Provider: "codex", ID: "pod", Seat: "s", Model: "gpt-5.4"}, os.Getenv("WORKER"), monitored))
	defer backend.Close()
	g, err := gateway.Load(strings.NewReader(`{"admin_env":"ADMIN","queue_limit":2,"wait_seconds":1,
 "seats":[{"id":"s","capacity":1,"key_env":"PLATFORM"}],
 "workers":[{"id":"pod","seat":"s","model":"gpt-5.4","url":"` + backend.URL + `","secret_env":"WORKER"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	g.Monitor(ctx)
	var posts atomic.Int32
	h := g.Handler(nil)
	edge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/responses" {
			if requireSocket && !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
				t.Error("WebSocket client fell back to HTTP")
				w.WriteHeader(http.StatusUpgradeRequired)
				return
			}
			if r.Method == http.MethodPost {
				posts.Add(1)
			}
		}
		h.ServeHTTP(w, r)
	}))
	defer edge.Close()
	args := []string{"exec", "--ephemeral", "--skip-git-repo-check", "--sandbox", "read-only", "--json",
		"--ignore-user-config", "--ignore-rules", "--disable", "plugins", "--disable", "apps", "--disable", "hooks", "-m", "gpt-5.4",
		"-c", `cli_auth_credentials_store="file"`, "-c", "check_for_update_on_startup=false"}
	if requireSocket || empty {
		// The default client can negotiate either transport. Pin each
		// empty-result case so an implicit fallback cannot mask a replay.
		args = append(args, "-c", `model_provider="loopback"`, "-c", `model_providers.loopback.name="Loopback"`,
			"-c", `model_providers.loopback.env_key="CODEX_API_KEY"`,
			"-c", `model_providers.loopback.wire_api="responses"`, "-c", fmt.Sprintf("model_providers.loopback.supports_websockets=%t", requireSocket),
			"-c", `model_providers.loopback.base_url="`+edge.URL+`/v1"`)
	} else {
		args = append(args, "-c", `openai_base_url="`+edge.URL+`/v1"`)
	}
	cmd := exec.CommandContext(ctx, path, append(args, "Check the offline local tool fixture.")...)
	cmd.Env = append(cliEnv(), "HOME="+t.TempDir(), "CODEX_HOME="+t.TempDir(), "SHELL=/bin/sh", "CODEX_API_KEY="+os.Getenv("PLATFORM"))
	cmd.Dir = t.TempDir()
	if err := os.WriteFile(filepath.Join(cmd.Dir, "README.md"), []byte(marker), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := cmd.CombinedOutput()
	if empty {
		if ctx.Err() != nil || err == nil || n.Load() != 2 || bytes.Count(out, []byte(`"type":"turn.failed"`)) != 1 ||
			bytes.Contains(out, []byte(`"type":"turn.completed"`)) || bytes.Contains(out, []byte("empty_message")) {
			t.Fatalf("expected failed client turn without replay, err=%v calls=%d", err, n.Load())
		}
		if !requireSocket && posts.Load() != 2 {
			t.Fatalf("expected a tool and a reply over HTTP, got %d requests", posts.Load())
		}
		if k := <-keys; k == "" || k != <-keys {
			t.Fatal("tool result did not reach the original upstream context")
		}
		r := httptest.NewRequest(http.MethodGet, "/admin/api/requests", nil)
		r.Header.Set("Authorization", "Bearer "+os.Getenv("ADMIN"))
		log := httptest.NewRecorder()
		h.ServeHTTP(log, r)
		var page telemetry.Page
		if log.Code != 200 || json.Unmarshal(log.Body.Bytes(), &page) != nil || len(page.Items) != 2 || page.Summary.Incomplete != 1 || page.Summary.Completed != 1 {
			t.Fatalf("expected one completed tool request and one failed reply, status=%d records=%d", log.Code, len(page.Items))
		}
		for _, rec := range page.Items {
			if rec.Outcome == telemetry.Incomplete && (rec.Reason != "empty_output" || rec.EmptyCause != "empty_message" || rec.FirstMS != nil || rec.Usage.Total == nil || *rec.Usage.Total != 62) {
				t.Fatalf("failed response lost empty message evidence or usage: %+v", rec)
			}
		}
		return
	}
	if err != nil || n.Load() != 2 || !strings.Contains(string(out), "NORA_E2E_OK") {
		t.Fatalf("client: %v, upstream calls %d, output %.2400s", err, n.Load(), out)
	}

	// Replay controls use HTTP even when the CLI listener requires WebSocket.
	control := httptest.NewServer(h)
	defer control.Close()
	for _, tc := range []struct{ thread, input, want string }{
		{"one", `"Remember EGRET"`, "EGRET"},
		{"two", `"What name?"`, "UNKNOWN"},
		{"one", `[{"role":"user","content":"Remember EGRET"},{"role":"assistant","content":"EGRET"},{"role":"user","content":"What name?"}]`, "EGRET"},
		{"one", `[{"role":"user","content":"Remember EGRET"},{"role":"assistant","content":"OK"},{"role":"user","content":"What name?"}]`, "EGRET"},
	} {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, control.URL+"/v1/responses", strings.NewReader(`{"model":"gpt-5.4","input":`+tc.input+`}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+os.Getenv("PLATFORM"))
		req.Header.Set("thread-id", tc.thread)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != 200 || !strings.Contains(string(data), tc.want) {
			t.Fatalf("thread %s: %d, %.300s", tc.thread, resp.StatusCode, data)
		}
	}
	if n.Load() != 6 {
		t.Fatal("unexpected upstream replay", n.Load())
	}
	// Authenticated tool round-trips and exact text continuations preserve
	// their own CLI cache keys. Other scopes and edited history start fresh.
	var k [6]string
	for i := range k {
		k[i] = <-keys
	}
	if k[0] == "" || k[0] != k[1] || k[0] == k[2] || k[2] == "" || k[2] == k[3] || k[2] != k[4] || k[4] == k[5] {
		t.Fatalf("unexpected upstream key changes %q", k)
	}
}
