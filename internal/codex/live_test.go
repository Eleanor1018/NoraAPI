package codex

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/gateway"
	"github.com/Eleanor1018/NoraAPI/internal/store"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

// TestLiveCLI spends real account quota. Only opt in with a dedicated Runner
// home, expected email and a model available to that account.
func TestLiveCLI(t *testing.T) {
	if os.Getenv("NORA_LIVE_TEST") != "1" {
		t.Skip("requires explicitly authorized live account")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	cli := Runner{Binary: "codex", Account: os.Getenv("NORA_ACCOUNT_EMAIL")}
	if err := cli.Verify(ctx); err != nil {
		t.Fatal("dedicated login or CLI validation failed:", err)
	}
	model := os.Getenv("NORA_MODEL")
	monitored := cli.Monitor(ctx, model)
	defer monitored.Close()
	if snapshot := monitored.AccountStatus(); !snapshot.Valid() || snapshot.Blocked() {
		t.Fatal("Codex account snapshot missing or blocked")
	}
	exerciseClient(t, ctx, monitored, model)
}

const probePrompt = "Use the local shell tool to run exactly cat README.md in the current directory. Reply only with the exact line it contains. Do not perform any other operation."

func exerciseClient(t *testing.T, ctx context.Context, cli worker.Runner, model string) {
	t.Helper()
	if model == "" {
		t.Fatal("set NORA_MODEL to an available Codex model")
	}
	admin, secret := rand.Text()+rand.Text(), rand.Text()+rand.Text()
	t.Setenv("TEST_ADMIN", admin)
	upstream := httptest.NewServer(worker.Handler(worker.Identity{Provider: "codex", ID: "cli", Seat: "test", Model: model}, secret, cli))
	defer upstream.Close()
	path := filepath.Join(t.TempDir(), "test.db")
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		t.Fatal(err)
	}
	boot := func() (*gateway.Gateway, *store.Store) {
		db, raw, err := store.Open(ctx, path, "", hex.EncodeToString(key[:]))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		g, err := gateway.LoadState(strings.NewReader(`{"admin_env":"TEST_ADMIN","queue_limit":4,"wait_seconds":5}`), db, raw)
		if err != nil {
			t.Fatal(err)
		}
		return g, db
	}
	g, db := boot()
	manage := func(resource string, body object) []byte {
		b, _ := json.Marshal(body)
		w := httptest.NewRecorder()
		r := httptest.NewRequestWithContext(ctx, "POST", "/admin/api/"+resource, bytes.NewReader(b))
		r.Header.Set("Authorization", "Bearer "+admin)
		g.Handler(nil).ServeHTTP(w, r)
		if w.Code != 201 {
			t.Fatalf("%s: HTTP %d", resource, w.Code)
		}
		return w.Body.Bytes()
	}
	manage("seats", object{"id": "test", "capacity": 1})
	manage("backends", object{"id": "cli", "seat": "test", "model": model, "provider": "codex", "protocol": "responses", "connection": "http", "kind": "runner", "secret": secret, "url": upstream.URL})
	var issued struct{ Key string }
	if json.Unmarshal(manage("keys", object{"seat": "test", "name": "client"}), &issued) != nil || issued.Key == "" {
		t.Fatal("key issuance failed")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	g, _ = boot()
	g.Monitor(ctx)
	edge := httptest.NewServer(g.Handler(nil))
	defer edge.Close()
	exerciseLocalTool(t, ctx, edge.URL, issued.Key, model)
}

// TestDeployedCLI is deliberately separate from the in-process live test.
// The only credential on this machine is a scoped gateway key.
func TestDeployedCLI(t *testing.T) {
	if os.Getenv("NORA_DEPLOYED_TEST") != "1" {
		t.Skip("requires a dedicated gateway key and permission to spend account quota")
	}
	origin := os.Getenv("NORA_TEST_ORIGIN")
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || origin != "https://"+u.Host {
		t.Fatal("NORA_TEST_ORIGIN must be an HTTPS origin without credentials or path")
	}
	key, model := os.Getenv("NORA_CLIENT_KEY"), os.Getenv("NORA_MODEL")
	if key == "" || model == "" {
		t.Fatal("set NORA_CLIENT_KEY and NORA_MODEL")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/v1/models", nil)
	if err != nil {
		t.Fatal("invalid gateway address")
	}
	req.Header.Set("Authorization", "Bearer "+key)
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal("could not reach gateway")
	}
	defer resp.Body.Close()
	var catalog struct{ Data []struct{ ID string } }
	if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&catalog) != nil {
		t.Fatalf("model discovery failed (HTTP %d)", resp.StatusCode)
	}
	if len(catalog.Data) != 1 || catalog.Data[0].ID != model {
		t.Fatal("expected a dedicated key scoped to the single selected model")
	}
	exerciseLocalTool(t, ctx, origin, key, model)
}

func exerciseLocalTool(t *testing.T, ctx context.Context, origin, key, model string) {
	t.Helper()
	marker := "NORA_" + rand.Text()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte(marker+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, "codex", "exec", "--ephemeral", "--skip-git-repo-check", "--sandbox", "read-only", "--ignore-user-config", "--ignore-rules", "--json", "--disable", "plugins", "--disable", "apps", "--disable", "hooks", "-m", model,
		"-c", `cli_auth_credentials_store="file"`, "-c", "check_for_update_on_startup=false", "-c", "openai_base_url="+strconv.Quote(origin+"/v1"), probePrompt)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "CODEX_HOME=" + t.TempDir(), "TMPDIR=" + t.TempDir(), "SHELL=/bin/sh", "CODEX_API_KEY=" + key}
	cmd.Dir = dir
	out, err := cmd.Output()
	commands, markerReads, found := localToolEvidence(out, marker)
	// Distinguish local tool execution from the model's final answer. The
	// command, marker and tool output must not appear in the test logs.
	t.Logf("client commands=%d marker_reads=%d reply_match=%t", commands, markerReads, found)
	if err != nil || commands != 1 || markerReads != 1 || !found {
		t.Fatalf("Codex did not complete the local tool round trip (process error %v, %d output bytes)", err, len(out))
	}
	t.Log("client-local file tool and final reply verified")
}

func localToolEvidence(out []byte, marker string) (commands, markerReads int, found bool) {
	for _, line := range bytes.Split(out, []byte("\n")) {
		var e struct {
			Type string
			Item struct {
				Type, Text string
				Output     string `json:"aggregated_output"`
				Exit       *int   `json:"exit_code"`
			}
		}
		if json.Unmarshal(line, &e) != nil || e.Type != "item.completed" {
			continue
		}
		switch e.Item.Type {
		case "command_execution":
			commands++
			if e.Item.Exit != nil && *e.Item.Exit == 0 && strings.TrimSpace(e.Item.Output) == marker {
				markerReads++
			}
		case "agent_message":
			found = strings.TrimSpace(e.Item.Text) == marker
		}
	}
	return
}

func TestLocalToolEvidence(t *testing.T) {
	const reply = `{"type":"item.completed","item":{"type":"agent_message","text":"fixture"}}`
	const read = `{"type":"item.completed","item":{"type":"command_execution","aggregated_output":"fixture","exit_code":0}}` + "\n"
	for _, tc := range []struct {
		name, events    string
		commands, reads int
		matched         bool
	}{
		{"verified", read + reply, 1, 1, true},
		{"answer alone", reply, 0, 0, true},
		{"failed command", strings.Replace(read, `"exit_code":0`, `"exit_code":1`, 1) + reply, 1, 0, true},
		{"missing exit code", strings.Replace(read, `,"exit_code":0`, "", 1) + reply, 1, 0, true},
		{"wrong final reply", read + reply + "\n" + strings.Replace(reply, "fixture", "other", 1), 1, 1, false},
		{"wrong marker", strings.Replace(read, "fixture", "other", 1) + reply, 1, 0, true},
		{"extra command", read + read + reply, 2, 2, true},
		{"missing reply", read, 1, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			commands, reads, matched := localToolEvidence([]byte(tc.events), "fixture")
			if commands != tc.commands || reads != tc.reads || matched != tc.matched {
				t.Fatalf("commands=%d marker_reads=%d reply_match=%t", commands, reads, matched)
			}
		})
	}
}
