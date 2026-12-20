package codex

import (
	"context"
	"encoding/json"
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
)

// No Runner or remote CLI. The real client must execute a local tool and
// return its call ID to the native model API through the gateway.
func TestOfflineDirectAPI(t *testing.T) {
	if os.Getenv("NORA_OFFLINE_TEST") != "1" || runtime.GOOS != "darwin" {
		t.Skip("opt in on macOS with NORA_OFFLINE_TEST=1")
	}
	cli, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"ADMIN", "PLATFORM", "VENDOR"} {
		t.Setenv(k, strings.Repeat(k, 8))
	}
	var n atomic.Int32
	const marker = "NORA_DIRECT_6517"
	mock := responses.New(func(ctx context.Context, _ string, q turn.Request, emit turn.Emit) error {
		if q.Model != "vendor/model" {
			t.Error("wrong upstream model")
		}
		switch n.Add(1) {
		case 1:
			return emit(turn.Event{Call: &turn.Call{ID: "call_local", Name: "exec_command", Arguments: `{"cmd":"cat README.md"}`}})
		case 2:
			for _, item := range q.Input {
				var x struct {
					ID     string `json:"call_id"`
					Output json.RawMessage
				}
				if json.Unmarshal(item, &x) == nil && x.ID == "call_local" && strings.Contains(string(x.Output), marker) {
					return emit(turn.Event{Delta: "DIRECT_TOOL_OK"})
				}
			}
		}
		return turn.ErrInvalid
	})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" || r.Header.Get("Authorization") != "Bearer "+os.Getenv("VENDOR") {
			w.WriteHeader(401)
			return
		}
		mock.ServeHTTP(w, r)
	}))
	defer upstream.Close()
	g, err := gateway.Load(strings.NewReader(`{"admin_env":"ADMIN","wait_seconds":2,"seats":[{"id":"s","capacity":1,"key_env":"PLATFORM"}],
	"backends":[{"id":"native","kind":"api","seat":"s","provider":"vendor","model":"gpt-5.4","upstream_model":"vendor/model","protocol":"responses","capacity":1,"secret_env":"VENDOR","base_url":"` + upstream.URL + `/v1"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	edge := httptest.NewServer(g.Handler(nil))
	defer edge.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	// The local client creates its own read-only sandbox for tool calls.
	cmd := exec.CommandContext(ctx, cli, "exec", "--ephemeral", "--skip-git-repo-check", "--sandbox", "read-only", "--json", "--ignore-user-config", "--ignore-rules", "--disable", "plugins", "--disable", "apps", "--disable", "hooks", "-m", "gpt-5.4",
		"-c", `cli_auth_credentials_store="file"`, "-c", "check_for_update_on_startup=false", "-c", `openai_base_url="`+edge.URL+`/v1"`, "Check the offline test file.")
	cmd.Dir = t.TempDir()
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "TMPDIR=" + t.TempDir(), "CODEX_HOME=" + t.TempDir(), "SHELL=/bin/sh", "CODEX_API_KEY=" + os.Getenv("PLATFORM")}
	if err := os.WriteFile(filepath.Join(cmd.Dir, "README.md"), []byte(marker), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := cmd.CombinedOutput()
	if err != nil || n.Load() != 2 || !strings.Contains(string(out), "DIRECT_TOOL_OK") {
		t.Fatalf("client error %v, %d requests, %.1600s", err, n.Load(), out)
	}
}
