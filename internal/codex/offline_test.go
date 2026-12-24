package codex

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

	"github.com/Eleanor1018/NoraAPI/internal/gateway"
	"github.com/Eleanor1018/NoraAPI/internal/responses"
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
			for _, raw := range q.Input {
				var output struct {
					ID     string `json:"call_id"`
					Type   string
					Output json.RawMessage
				}
				if json.Unmarshal(raw, &output) == nil && output.Type == "function_call_output" && output.ID == "call_test" && strings.Contains(string(output.Output), marker) {
					return emit(turn.Event{Delta: "NORA_E2E_OK"})
				}
			}
			t.Error("local tool result or call ID lost")

			return emit(turn.Event{Delta: "missing"})
		case 3, 4, 5:
			// Full history must be sent exactly once. No state may leak from another turn.
			raw, _ := json.Marshal(q.Input)
			text := string(raw)
			if strings.Contains(text, marker) || strings.Count(text, "EGRET") > 1 || strings.Contains(text, "call_test") {
				t.Error("duplicated or cross-session history")
			}
			if strings.Contains(text, "EGRET") {
				return emit(turn.Event{Delta: "EGRET"})
			}
			return emit(turn.Event{Delta: "UNKNOWN"})
		}
		return turn.ErrInvalid
	})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" || r.Header.Get("Authorization") != "Bearer offline-placeholder" {
			w.WriteHeader(403)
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
	edge := httptest.NewServer(g.Handler(nil))
	defer edge.Close()
	cmd := exec.CommandContext(ctx, path, "exec", "--ephemeral", "--skip-git-repo-check", "--sandbox", "read-only", "--json", "--ignore-user-config", "--ignore-rules", "--disable", "plugins", "--disable", "apps", "--disable", "hooks", "-m", "gpt-5.4",
		"-c", `cli_auth_credentials_store="file"`, "-c", "check_for_update_on_startup=false", "-c", `openai_base_url="`+edge.URL+`/v1"`, "Check the offline local tool fixture.")
	cmd.Env = append(cliEnv(), "HOME="+t.TempDir(), "CODEX_HOME="+t.TempDir(), "SHELL=/bin/sh", "CODEX_API_KEY="+os.Getenv("PLATFORM"))
	cmd.Dir = t.TempDir()
	if err := os.WriteFile(filepath.Join(cmd.Dir, "README.md"), []byte(marker), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := cmd.CombinedOutput()
	if err != nil || n.Load() != 2 || !strings.Contains(string(out), "NORA_E2E_OK") {
		t.Fatalf("client: %v, upstream calls %d, output %.2400s", err, n.Load(), out)
	}

	for _, tc := range []struct{ thread, input, want string }{
		{"one", `"Remember EGRET"`, "EGRET"},
		{"two", `"What name?"`, "UNKNOWN"},
		{"one", `[{"role":"user","content":"Remember EGRET"},{"role":"assistant","content":"OK"},{"role":"user","content":"What name?"}]`, "EGRET"},
	} {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, edge.URL+"/v1/responses", strings.NewReader(`{"model":"gpt-5.4","input":`+tc.input+`}`))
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
	if n.Load() != 5 {
		t.Fatal("unexpected upstream replay", n.Load())
	}
}
