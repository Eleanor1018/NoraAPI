//go:build darwin

package gateway

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// TestOfflineFleetCodex runs two real client processes with separate homes.
// Only loopback WebSocket traffic to this test gateway is allowed. Both
// mock CLIs have to accept a first turn before either can hand off a tool.
func TestOfflineFleetCodex(t *testing.T) {
	if os.Getenv("NORA_OFFLINE_TEST") != "1" {
		t.Skip("opt in with NORA_OFFLINE_TEST=1 on macOS")
	}
	cli, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	cli, err = filepath.Abs(cli)
	if err != nil {
		t.Fatal(err)
	}
	gate := make(chan struct{})
	var started atomic.Int32
	pattern := regexp.MustCompile(`NORA_[A-Z2-7]{26,}`)
	f := newFleet(t, func(_ string) fleetRunner {
		var invocation atomic.Int32
		// The worker handler serializes this instance, including CLI teardown.
		var scope string
		return func(ctx context.Context, q turn.Request, emit turn.Emit) error {
			switch invocation.Add(1) {
			case 1:
				if q.Scope == "" {
					return turn.ErrInvalid
				}
				scope = q.Scope
				if started.Add(1) == 2 {
					close(gate)
				}
				select {
				case <-gate:
				case <-ctx.Done():
					return ctx.Err()
				}
				return emit(turn.Event{Call: &turn.Call{ID: "same_call", Name: "list_mcp_resources", Arguments: `{"server":"local"}`}})
			case 2:
				if q.Scope != scope {
					t.Error("tool returned under a different session scope")
					return turn.ErrInvalid
				}
				for _, raw := range q.Input {
					var item struct {
						Type   string
						ID     string `json:"call_id"`
						Output json.RawMessage
					}
					if json.Unmarshal(raw, &item) == nil && item.Type == "function_call_output" && item.ID == "same_call" {
						values := pattern.FindAll(item.Output, 2)
						if len(values) == 1 {
							return emit(turn.Event{Delta: string(values[0])})
						}
					}
				}
				t.Error("missing client-local tool result")
			}
			return turn.ErrInvalid
		}
	})
	edge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/responses" {
			if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
				t.Error("silent HTTP fallback")
				w.WriteHeader(http.StatusUpgradeRequired)
				return
			}
			// Deliberately collide the two client-supplied hints.
			r.Header.Del("Thread_id")
			r.Header.Set("Thread-Id", fleetThread)
		}
		f.server.Config.Handler.ServeHTTP(w, r)
	}))
	defer edge.Close()

	path := "/usr/bin:/bin:/usr/sbin:/sbin"
	if node, err := exec.LookPath("node"); err == nil {
		path += ":" + filepath.Dir(node)
	}
	profile := fmt.Sprintf(`(version 1)(allow default)(deny network*)(allow network-outbound (remote tcp "localhost:%s"))`, strings.TrimPrefix(edge.URL, "http://127.0.0.1:"))
	private := []string{fleetThread, os.Getenv("LAPTOP"), os.Getenv("DESKTOP")}
	done := make(chan bool, 2)
	for _, key := range []string{"LAPTOP", "DESKTOP"} {
		marker := "NORA_" + rand.Text()
		private = append(private, marker)
		dir := t.TempDir()
		script := filepath.Join(dir, "marker.py")
		if err := os.WriteFile(script, []byte(markerServer), 0600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(f.ctx, "/usr/bin/sandbox-exec", "-p", profile, cli, "exec", "--ephemeral", "--sandbox", "read-only", "--json", "--ignore-user-config", "--ignore-rules", "--skip-git-repo-check",
			"--disable", "plugins", "--disable", "apps", "--disable", "hooks", "-m", "gpt-5.4",
			"-c", `cli_auth_credentials_store="file"`, "-c", "check_for_update_on_startup=false",
			"-c", `mcp_servers.local.command="/usr/bin/python3"`, "-c", fmt.Sprintf(`mcp_servers.local.args=["-I","-S",%q]`, script),
			"-c", `model_provider="fixture"`, "-c", `model_providers.fixture.name="Fixture"`,
			"-c", `model_providers.fixture.env_key="FIXTURE_KEY"`,
			"-c", `model_providers.fixture.wire_api="responses"`, "-c", `model_providers.fixture.supports_websockets=true`,
			"-c", `model_providers.fixture.base_url="`+edge.URL+`/v1"`, "Read the local test marker.")
		cmd.Env = []string{"PATH=" + path, "HOME=" + t.TempDir(), "CODEX_HOME=" + t.TempDir(), "TMPDIR=" + t.TempDir(), "SHELL=/bin/sh", "FIXTURE_KEY=" + os.Getenv(key)}
		cmd.Dir = dir
		cmd.WaitDelay = 2 * time.Second
		if err := os.WriteFile(filepath.Join(cmd.Dir, "README.md"), []byte(marker+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		go func() {
			result, err := cmd.Output()
			var match bool
			for _, line := range bytes.Split(result, []byte("\n")) {
				var event struct {
					Type string
					Item struct{ Type, Text string }
				}
				if json.Unmarshal(line, &event) == nil && event.Type == "item.completed" && event.Item.Type == "agent_message" {
					match = strings.TrimSpace(event.Item.Text) == marker
				}
			}
			done <- err == nil && match
		}()
	}
	for range 2 {
		if !<-done {
			t.Error("client failed to read or return its own isolated marker")
		}
	}
	f.checkIdle(t)
	page := requestLog(t, f.server.Config.Handler, "", private...)
	if page.Total != 4 || page.Summary.Completed != 4 || readMetrics(t, f.server.Config.Handler, "", private...).AffinityHits != 2 {
		t.Fatalf("unexpected client turns: completed=%d total=%d", page.Summary.Completed, page.Total)
	}
}

// With a process-wide network sandbox a second macOS shell sandbox cannot
// be nested. This stdio fixture exposes exactly one client-local resource,
// read from disk only in response to the client's resources/list call.
const markerServer = `
import json, pathlib, sys
for line in sys.stdin:
    q = json.loads(line)
    if "id" not in q:
        continue
    method = q["method"]
    if method == "initialize":
        data = dict(protocolVersion=q["params"]["protocolVersion"], capabilities={"resources":{},"tools":{}}, serverInfo=dict(name="local",version="1"))
    elif method == "resources/list":
        marker = pathlib.Path(__file__).with_name("README.md").read_text().strip()
        data = dict(resources=[dict(uri="test://local/file",name=marker)])
    elif method == "tools/list":
        data = dict(tools=[])
    elif method == "resources/templates/list":
        data = dict(resourceTemplates=[])
    else:
        print(json.dumps(dict(jsonrpc="2.0",id=q["id"],error=dict(code=-32601,message="Method not found"))),flush=True)
        continue
    print(json.dumps(dict(jsonrpc="2.0",id=q["id"],result=data)),flush=True)
`
