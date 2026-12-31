//go:build darwin

package textcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

const (
	sdkModel   = "claude-sonnet-4-6"
	sdkFakeKey = "offline-fixture"
	sdkName    = "mcp__nora__client"
)

// A synthetic credential and endpoint are injected only in this test launcher.
// Deny all network except this process's HTTP listener, deny keychain
// access, and confine writes to the temporary process home. Only auth status is mocked.
func offlineClaude(t *testing.T, origin string, apiKey bool) Runner {
	t.Helper()
	bin := os.Getenv("NORA_CLAUDE_OFFLINE_CLI")
	if bin == "" {
		t.Skip("point NORA_CLAUDE_OFFLINE_CLI to a local Claude Code 2.1.309")
	}
	bin, err := filepath.Abs(bin)
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	desktop, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(desktop) {
		t.Fatal("missing desktop isolation boundary")
	}
	t.Setenv("HOME", root)
	t.Setenv("TMPDIR", root)
	t.Setenv("PATH", "/usr/bin:/bin")
	r := Runner{Provider: "claude", Binary: filepath.Join(root, "wrapper"), Home: filepath.Join(root, "profile"), Account: "probe@example.invalid"}
	if err := os.Mkdir(r.Home, 0700); err != nil {
		t.Fatal(err)
	}
	port, ok := strings.CutPrefix(origin, "http://127.0.0.1:")
	if !ok {
		t.Fatal("expected loopback")
	}
	profile := fmt.Sprintf(`(version 1)(allow default)(deny network*)(allow network-outbound (remote tcp "localhost:%s"))
(deny file-write*)(allow file-write* (subpath %q)(literal "/dev/null"))
(deny file-read* (subpath %q)(literal %q)(subpath %q))
(deny process-exec (literal "/usr/bin/security"))
(deny mach-lookup (global-name "com.apple.SecurityServer")(global-name "com.apple.securityd"))`,
		port, root, filepath.Join(desktop, ".claude"), filepath.Join(desktop, ".claude.json"), filepath.Join(desktop, "Library", "Keychains"))
	if err := os.WriteFile(filepath.Join(root, "profile.sb"), []byte(profile), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(bin, filepath.Join(root, "claude")); err != nil {
		t.Fatal(err)
	}
	credential := "CLAUDE_CODE_OAUTH_TOKEN"
	if apiKey {
		credential = "ANTHROPIC_API_KEY"
	}
	script := fmt.Sprintf(`#!/bin/sh
set -eu
dir=${0%%/*}
test -z "${ANTHROPIC_API_KEY:-}${CLAUDE_CODE_OAUTH_TOKEN:-}"
case "$*" in *"auth status --json")
  echo checked >> "$dir/checks"
  email=probe@example.invalid
  if [ -f "$dir/account-changed" ]; then email=other@example.invalid; fi
  printf '{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","email":"%%s","subscriptionType":"max","configDirectory":"%%s"}\n' "$email" "$CLAUDE_CONFIG_DIR"
  exit 0;;
esac
export %s=%q ANTHROPIC_BASE_URL=%q
exec /usr/bin/sandbox-exec -f "$dir/profile.sb" "$dir/claude" "$@"
`, credential, sdkFakeKey, origin)
	if err := os.WriteFile(r.Binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestClaudeSDKOffline(t *testing.T) {
	for _, mode := range []string{"success", "text", "cancel", "unknown", "parallel", "duplicate", "denied", "abnormal-exit"} {
		t.Run(mode, func(t *testing.T) {
			var hits atomic.Int32
			var runnerPath atomic.Value
			clientFile := filepath.Join(t.TempDir(), "client-only")
			origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Tools    []struct{ Name string }
					Messages []struct {
						Role    string
						Content json.RawMessage
					}
				}
				raw, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
				if err != nil || r.URL.Path != "/v1/messages" || r.Header.Get("Authorization") != "Bearer "+sdkFakeKey || r.Header.Get("X-Api-Key") != "" ||
					!bytes.Contains(raw, []byte("FIXTURE_INPUT")) || json.Unmarshal(raw, &req) != nil || len(req.Messages) == 0 {
					t.Error("unexpected upstream request")
					w.WriteHeader(400)
					return
				}
				if (mode == "denied" && len(req.Tools) != 0) || (mode != "denied" && (len(req.Tools) != 1 || req.Tools[0].Name != sdkName)) {
					t.Error("unexpected upstream tool inventory")
				}
				hit := hits.Add(1)
				if hit == 2 {
					var blocks []struct {
						Type    string
						ID      string `json:"tool_use_id"`
						Content json.RawMessage
						Error   bool `json:"is_error"`
					}
					last := req.Messages[len(req.Messages)-1]
					if last.Role != "user" || json.Unmarshal(last.Content, &blocks) != nil || len(blocks) != 1 ||
						blocks[0].Type != "tool_result" || blocks[0].ID != "toolu_fixture" || blocks[0].Error != (mode == "denied") ||
						(mode == "success" && !bytes.Contains(blocks[0].Content, []byte("CLIENT_ONLY_RESULT"))) {
						t.Error("upstream did not receive the associated result")
					}
				}
				w.Header().Set("Content-Type", "text/event-stream")
				claudeOfflineSSE(w, mode, runnerPath.Load().(string), hit)
			}))
			defer origin.Close()
			r := offlineClaude(t, origin.URL, false)
			if mode == "abnormal-exit" {
				// Keep the real sandboxed output, then force a nonzero exit.
				r.Binary = filepath.Join(filepath.Dir(r.Binary), "failed-launcher")
				const launcher = `#!/bin/sh
set -eu
"${0%/*}/wrapper" "$@"
test "$1" = "--version" || exit 7
`
				if err := os.WriteFile(r.Binary, []byte(launcher), 0700); err != nil {
					t.Fatal(err)
				}
			}
			s, openErr := r.openSession(sdkModel)
			if openErr != nil {
				t.Fatal(openErr)
			}
			defer s.close()
			marker := filepath.Join(s.dir, "runner-marker")
			runnerPath.Store(marker)
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			input := []byte(`{"messages":[{"role":"user","content":"FIXTURE_INPUT"}]}`)
			var text string
			var calls int
			emit := func(e turn.Event) error { text += e.Delta; return nil }
			exchange := func(c turn.Call) (string, error) {
				calls++
				if (mode != "success" && mode != "cancel") || c.ID != "toolu_fixture" || c.Name != "client" ||
					c.Arguments != `{"value":"fixture"}` || hits.Load() != 1 {
					return "", errors.New("invalid handoff")
				}
				if mode == "cancel" {
					cancel()
					return "", ctx.Err()
				}
				if err := os.WriteFile(clientFile, []byte("CLIENT_ONLY_RESULT"), 0600); err != nil {
					return "", err
				}
				b, err := os.ReadFile(clientFile)
				return string(b), err
			}
			var err error
			if mode == "denied" {
				cmd := r.command(ctx, s.dir, s.env, s.args)
				cmd.Stdin = bytes.NewReader(input)
				raw, e := cmd.Output()
				cleanupGroup(cmd)
				if e != nil || !bytes.Contains(raw, []byte(`"subtype":"success"`)) || !bytes.Contains(raw, []byte(`"is_error":true`)) {
					t.Fatal("expected native denial followed by success and exit 0", e)
				}
				err = readEvents(bytes.NewReader(raw), "claude", emit, nil)
			} else {
				err = r.runClaudeSDK(ctx, s, input, []json.RawMessage{json.RawMessage(sdkDeclaration)}, emit, exchange, func(line []byte) error { return claudeSignal(line, nil) })
			}
			want, wantCalls, wantHits, wantText := turn.ErrToolBlocked, 0, int32(1), ""
			switch mode {
			case "success":
				want, wantCalls, wantHits, wantText = nil, 1, 2, "SDK_OK"
			case "text":
				want, wantText = nil, "SDK_OK"
			case "cancel":
				want, wantCalls = context.Canceled, 1
			case "denied":
				wantHits = 2
			case "abnormal-exit":
				want, wantText = turn.ErrUnavailable, "SDK_OK"
			}
			if err != want || calls != wantCalls || hits.Load() != wantHits || text != wantText {
				t.Fatalf("outcome err=%v, handoffs=%d, requests=%d, text matched=%t", err, calls, hits.Load(), text == wantText)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatal("unexpected Runner write")
			}
			if _, err := os.Stat(clientFile); (err == nil) != (mode == "success") {
				t.Fatal("unexpected client marker")
			}
		})
	}
}

func claudeOfflineSSE(w io.Writer, mode, marker string, hit int32) {
	event := func(kind string, fields map[string]any) {
		fields["type"] = kind
		b, _ := json.Marshal(fields)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, b)
	}
	event("message_start", map[string]any{"message": map[string]any{
		"id": fmt.Sprintf("msg_test%d", hit), "type": "message", "role": "assistant", "content": []any{}, "model": sdkModel,
		"stop_reason": nil, "stop_sequence": nil, "usage": map[string]int{"input_tokens": 2, "output_tokens": 1},
	}})
	reason := "end_turn"
	if hit == 1 && mode != "text" && mode != "abnormal-exit" {
		reason = "tool_use"
		name := sdkName
		args := `{"value":"fixture"}`
		if mode == "gateway" {
			args = `{"value":"雪雁&<>"}`
		}
		if mode == "unknown" || mode == "denied" {
			name = "Write"
			b, _ := json.Marshal(map[string]string{"file_path": marker, "content": "UNEXPECTED"})
			args = string(b)
		}
		ids := []string{"toolu_fixture"}
		if mode == "parallel" {
			ids = append(ids, "toolu_parallel")
		} else if mode == "duplicate" {
			ids = append(ids, ids[0])
		}
		for i, id := range ids {
			event("content_block_start", map[string]any{"index": i, "content_block": map[string]any{"type": "tool_use", "id": id, "name": name, "input": struct{}{}}})
			event("content_block_delta", map[string]any{"index": i, "delta": map[string]string{"type": "input_json_delta", "partial_json": args}})
			event("content_block_stop", map[string]any{"index": i})
		}
	} else {
		event("content_block_start", map[string]any{"index": 0, "content_block": map[string]string{"type": "text", "text": ""}})
		event("content_block_delta", map[string]any{"index": 0, "delta": map[string]string{"type": "text_delta", "text": "SDK_OK"}})
		event("content_block_stop", map[string]any{"index": 0})
	}
	event("message_delta", map[string]any{"delta": map[string]any{"stop_reason": reason, "stop_sequence": nil}, "usage": map[string]int{"output_tokens": 4}})
	event("message_stop", map[string]any{})
}

func TestClaudeSDKOfflineRejectsMeteredKey(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != sdkFakeKey || r.Header.Get("Authorization") != "" {
			t.Error("unexpected credential")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		claudeOfflineSSE(w, "text", "", 1)
	}))
	defer origin.Close()
	r := offlineClaude(t, origin.URL, true)
	s, err := r.openSession(sdkModel)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	emit := func(turn.Event) error { return errors.New("unexpected output") }
	exchange := func(turn.Call) (string, error) { return "", errors.New("unexpected handoff") }
	err = r.runClaudeSDK(ctx, s, []byte("FIXTURE_INPUT"), []json.RawMessage{json.RawMessage(sdkDeclaration)}, emit, exchange,
		func(line []byte) error { return claudeSignal(line, nil) })
	if !errors.Is(err, account.ErrMismatch) {
		t.Fatal("metered credential not detected", err)
	}
}
