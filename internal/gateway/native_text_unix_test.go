//go:build unix

package gateway

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/textcli"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

// Exercise the real transcript, process and usage adapters with a local
// executable in place of each CLI. No installed client or login is needed.
func TestNativeSubscriptionProcess(t *testing.T) {
	tokens(t)
	const cli = `#!/bin/sh
set -eu
test -z "${ANTHROPIC_API_KEY:-}${GEMINI_API_KEY:-}${NORA_WORKER_KEY:-}"
case "$*" in
 *"auth status --json")
  printf '{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","email":"owner@example.org","configDirectory":"%s"}\n' "$CLAUDE_CONFIG_DIR"
  exit 0;;
 "models list --output-format json")
  echo '{"active":"owner@example.org"}' > "$GEMINI_CLI_HOME/.gemini/google_accounts.json"
  echo '[{"modelID":"gemini-test"}]'; exit 0;;
 "login --status")
  echo 'Signed in as owner@example.org (Google OAuth).'; exit 0;;
esac
IFS= read -r line
case "$line" in
 *"@"*) exit 1;;
 *sys-private*first-private*assistant*reply-private*last-private*) ;;
 *) exit 1;;
esac
case "$*" in
 *"--tools  --strict-mcp-config"*)
  echo '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"ok"}}}'
  echo '{"type":"result","subtype":"success","is_error":false,"usage":{"input_tokens":8,"cache_read_input_tokens":4,"output_tokens":2}}';;
 *"--policy "*)
  echo '{"type":"message","role":"assistant","delta":true,"content":"ok"}'
  echo '{"type":"result","status":"success","stats":{"input_tokens":12,"cached":4,"output_tokens":2,"total_tokens":14}}';;
 *"--agent nora "*)
  echo '{"event":"init","conversation_id":"abc","init":{"model":"gemini-test"}}'
  echo '{"event":"step_update","step_update":{"conversation_id":"abc","step_type":"agent_response","state":"DONE","text_delta":"ok"}}'
  echo '{"event":"result","result":{"conversation_id":"abc","num_turns":1,"response":"ok","status":"SUCCESS","usage":{"input_tokens":8,"cache_read_tokens":4,"output_tokens":2,"total_tokens":10}}}';;
 *) exit 1;;
esac
`
	for _, provider := range []string{"claude", "gemini", "antigravity"} {
		t.Run(provider, func(t *testing.T) {
			r := textcli.Runner{Provider: provider, Binary: filepath.Join(t.TempDir(), "cli"), Home: t.TempDir(), Account: "owner@example.org"}
			if os.Chmod(r.Home, 0700) != nil || os.WriteFile(r.Binary, []byte(cli), 0700) != nil {
				t.Fatal("failed to create CLI fixture")
			}
			model, path := "gemini-test", "/v1beta/models/gemini-test:streamGenerateContent?alt=sse"
			body := `{"systemInstruction":{"parts":[{"text":"sys-private"}]},"contents":[
				{"parts":[{"text":"first-private"}]},{"role":"model","parts":[{"text":"reply-private"}]},
				{"role":"user","parts":[{"text":"@last-private"}]}]}`
			end, cache := "STOP", `"cachedContentTokenCount":4`
			if provider == "claude" {
				model, path = "claude-test", "/v1/messages"
				body = `{"model":"claude-test","max_tokens":64,"stream":true,"system":"sys-private","messages":[
					{"role":"user","content":"first-private"},{"role":"assistant","content":"reply-private"},
					{"role":"user","content":"@last-private"}]}`
				end, cache = "message_stop", `"cache_read_input_tokens":4`
			} else {
				login := filepath.Join(r.Home, ".gemini", "oauth_creds.json")
				if provider == "antigravity" {
					login = filepath.Join(r.Home, ".gemini", "antigravity-cli", "antigravity-oauth-token-unified")
				}
				if os.MkdirAll(filepath.Dir(login), 0700) != nil || os.WriteFile(login, []byte("fixture"), 0600) != nil {
					t.Fatal("failed to create synthetic profile")
				}
			}
			id := worker.Identity{ID: "home", Provider: provider, Model: model, Seat: "s", AuthMode: account.Subscription}
			srv := httptest.NewServer(worker.Handler(id, os.Getenv("SECRET"), r))
			defer srv.Close()
			g := nativeSubscription(t, provider, model, srv.URL)
			h := g.Handler(nil)
			out := call(h, "POST", path, "KEY", body)
			text := out.Body.String()
			if out.Code != 200 || !out.Flushed || !strings.Contains(text, `"text":"ok"`) || !strings.Contains(text, end) ||
				!strings.Contains(text, cache) || strings.Contains(text, "private") {
				t.Fatalf("native CLI stream: %d %s", out.Code, text)
			}
			s := requestLog(t, h, "", "private", r.Home, r.Account).Summary
			if s.Completed != 1 || s.InputTokens != 12 || s.OutputTokens != 2 || s.CachedTokens != 4 || s.TotalTokens != 14 {
				t.Fatalf("wrong normalized usage: %+v", s)
			}
		})
	}
}
