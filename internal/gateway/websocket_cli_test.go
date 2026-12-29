//go:build darwin

package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

// Stop silent HTTP fallback from making a WebSocket regression look successful.
func TestOfflineSocketCodex(t *testing.T) {
	if os.Getenv("NORA_OFFLINE_TEST") != "1" {
		t.Skip("requires a local Codex CLI and sandbox-exec")
	}
	cli, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	tokens(t)
	const model = "gpt-5.4"
	runner := &socketCLIWorker{}
	up := httptest.NewServer(worker.Handler(worker.Identity{ID: "pod", Seat: "s", Model: model}, os.Getenv("SECRET"), runner))
	defer up.Close()
	conf := strings.NewReplacer("http://localhost:9000", up.URL, `"model":"model"`, `"model":"gpt-5.4"`).Replace(config)
	g, err := Load(strings.NewReader(conf))
	if err != nil {
		t.Fatal(err)
	}
	g.pool.Observe("pod", true)
	var attempts, posts atomic.Int32
	handler := g.Handler(nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/responses" {
			if r.Method == http.MethodPost {
				posts.Add(1)
				w.WriteHeader(400)
				return
			}
			if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
				attempts.Add(1)
			}
		}
		handler.ServeHTTP(w, r)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	profile := fmt.Sprintf(`(version 1)(allow default)(deny network*)(allow network-outbound (remote tcp "localhost:%s"))`, strings.TrimPrefix(srv.URL, "http://127.0.0.1:"))
	cmd := exec.CommandContext(ctx, "/usr/bin/sandbox-exec", "-p", profile, cli,
		"exec", "--ephemeral", "--json", "--ignore-user-config", "--ignore-rules", "--sandbox", "read-only", "--skip-git-repo-check",
		"--disable", "plugins", "--disable", "apps", "--disable", "hooks", "-m", model,
		"-c", `cli_auth_credentials_store="file"`, "-c", `check_for_update_on_startup=false`,
		"-c", `model_provider="fixture"`, "-c", `model_providers.fixture.name="Fixture"`,
		"-c", `model_providers.fixture.env_key="FIXTURE_KEY"`,
		"-c", `model_providers.fixture.wire_api="responses"`, "-c", `model_providers.fixture.supports_websockets=true`,
		"-c", `model_providers.fixture.base_url="`+srv.URL+`/v1"`, "Test WebSocket transport.")
	path := "/usr/bin:/bin:/usr/sbin:/sbin"
	if node, err := exec.LookPath("node"); err == nil {
		path += ":" + filepath.Dir(node)
	}
	cmd.Dir = t.TempDir()
	cmd.Env = []string{"PATH=" + path, "HOME=" + t.TempDir(), "TMPDIR=" + t.TempDir(), "CODEX_HOME=" + t.TempDir(), "SHELL=/bin/sh", "FIXTURE_KEY=" + os.Getenv("KEY")}
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.CombinedOutput()
	if err != nil || attempts.Load() < 1 || posts.Load() != 0 || !bytes.Contains(out, []byte("private-output")) || runner.invocations.Load() != 2 || g.pool.Status().Completed != 2 {
		t.Fatalf("err=%v upgrades=%d posts=%d dispatched=%d out=%.1600s", err, attempts.Load(), posts.Load(), runner.invocations.Load(), out)
	}
}

type socketCLIWorker struct{ invocations atomic.Int32 }

func (s *socketCLIWorker) Run(ctx context.Context, q turn.Request, emit turn.Emit) error {
	if s.invocations.Add(1) == 1 {
		// This built-in runs inside the client, without invoking a shell or an MCP server.
		return emit(turn.Event{Call: &turn.Call{ID: "call_1", Name: "list_mcp_resources", Arguments: "{}"}})
	}
	for _, b := range q.Input {
		var item struct {
			Type   string
			ID     string `json:"call_id"`
			Output json.RawMessage
		}
		if json.Unmarshal(b, &item) == nil && item.Type == "function_call_output" && item.ID == "call_1" && len(item.Output) > 0 {
			return (usageRunner{}).Run(ctx, q, emit)
		}
	}
	return turn.ErrInvalid
}
