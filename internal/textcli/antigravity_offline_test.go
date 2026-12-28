//go:build darwin

package textcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

const agyOfflineModel = "gemini-4-neon-high"

// Run the real agy with a synthetic profile. The test adds an OS-level
// outbound restriction to the production sandbox, allowing only this fixture.
func TestAntigravityOfflineCLI(t *testing.T) {
	cli := os.Getenv("NORA_ANTIGRAVITY_OFFLINE_CLI")
	if cli == "" {
		t.Skip("point NORA_ANTIGRAVITY_OFFLINE_CLI at the agy 1.6.4 executable")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("PATH", "/usr/bin:/bin")
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY"} {
		t.Setenv(k, "")
	}
	r := agyFixture(t)
	r.Binary = cli
	for _, tc := range []struct {
		name, part, denied string
	}{
		{"text", `{"text":"offline-response"}`, ""},
		{"manage_task", `{"functionCall":{"name":"manage_task","args":{"Action":"list"}}}`, "tool call denied by pre-tool hook: text only"},
		{"read_file", `{"functionCall":{"name":"read_file","args":{"Path":"/offline-witness"}}}`, `unknown tool: \"read_file\"`},
		{"run_command", `{"functionCall":{"name":"run_command","args":{"CommandLine":"echo unexpected","toolSummary":"Test command","WaitMsBeforeAsync":500}}}`, `unknown tool: \"run_command\"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if requests.Add(1) != 1 || req.Method != "POST" || req.URL.Path != "/v1beta/models/gemini-4-neon:streamGenerateContent" {
					t.Errorf("unexpected request: %s %s", req.Method, req.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				var body struct {
					Contents, SystemInstruction json.RawMessage
					Tools                       []struct{ FunctionDeclarations []struct{ Name string } }
				}
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if !bytes.Contains(body.Contents, []byte("offline-prompt")) || !bytes.Contains(body.SystemInstruction, []byte(transcriptTask)) {
					t.Error("missing user prompt or custom agent instructions")
				}
				// init.tools includes the CLI's whole registry. Check what the
				// model actually received, including the residual task tool.
				if len(body.Tools) != 1 || len(body.Tools[0].FunctionDeclarations) != 1 || body.Tools[0].FunctionDeclarations[0].Name != "manage_task" {
					t.Errorf("unexpected tool declarations: %+v", body.Tools)
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprintf(w, `data: {"candidates":[{"content":{"role":"model","parts":[%s]},"finishReason":"STOP"}],"usageMetadata":{"cachedContentTokenCount":12,"promptTokenCount":20,"candidatesTokenCount":3,"totalTokenCount":23}}`+"\n\n", tc.part)
			}))
			defer server.Close()

			out := runOfflineAgy(t, r, server)
			if requests.Load() != 1 {
				t.Fatalf("got %d model calls, want one", requests.Load())
			}
			var text string
			var total, input, cached int64
			err := readAgyStream(bytes.NewReader(out), agyOfflineModel, func(e turn.Event) error {
				text += e.Delta
				if e.Usage != nil && e.Usage.Total != nil {
					total += *e.Usage.Total
					if e.Usage.Input != nil && e.Usage.Cached != nil {
						input += *e.Usage.Input
						cached += *e.Usage.Cached
					}
				}
				return nil
			}, nil)
			if tc.denied == "" {
				if err != nil || strings.TrimSpace(text) != "offline-response" || total != 23 || input != 20 || cached != 12 {
					t.Fatalf("text=%q input=%d cached=%d total=%d err=%v", text, input, cached, total, err)
				}
				return
			}
			// The CLI can report SUCCESS after a blocked tool. Check both
			// pre-execution denial and rejection by the production parser.
			if !bytes.Contains(out, []byte(tc.denied)) || !errors.Is(err, turn.ErrUnavailable) || text != "" {
				t.Fatalf("unexpected tool outcome: %v, %s", err, out)
			}
		})
	}
	if b, err := os.ReadFile(r.agyLoginFile()); err != nil || string(b) != "fixture" {
		t.Fatal("changed the synthetic login")
	}
	if files, err := os.ReadDir(filepath.Dir(r.agyLoginFile())); err != nil || len(files) != 1 {
		t.Fatal("wrote session state to the login directory")
	}
}

func runOfflineAgy(t *testing.T, r Runner, server *httptest.Server) []byte {
	t.Helper()
	var out []byte
	err := r.withSession(agyOfflineModel, func(s session) error {
		i := slices.Index(s.args, "--settings")
		var settings map[string]any
		if i < 0 || i+1 >= len(s.args) || json.Unmarshal([]byte(s.args[i+1]), &settings) != nil {
			t.Fatal("missing agy settings")
		}
		settings["modelProvider"] = "gemini"
		data, err := json.Marshal(settings)
		if err != nil {
			return err
		}
		s.args[i+1] = string(data)
		s.env = append(s.env, "GEMINI_API_KEY=offline-fixture", "GOOGLE_GEMINI_BASE_URL="+server.URL)
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		cmd := r.command(ctx, s.dir, s.env, s.args)
		i = slices.Index(cmd.Args, "-p")
		if cmd.Path != "/usr/bin/sandbox-exec" || i < 0 || i+1 >= len(cmd.Args) {
			t.Fatal("missing agy sandbox")
		}
		cmd.Args[i+1] += fmt.Sprintf(`
(deny network*)
(allow network-bind network-inbound (local tcp "localhost:*"))
(allow network-outbound (remote tcp "localhost:%d"))
(deny mach-lookup)
(deny file-read-data file-write* (subpath "/Users"))
(allow file-read-data (literal (param "AGY")))
`, server.Listener.Addr().(*net.TCPAddr).Port)
		cmd.Stdin = bytes.NewReader(agyInput([]byte("offline-prompt")))
		cmd.Stderr = os.Stderr
		out, err = cmd.Output()
		if cmd.Process != nil {
			cleanupGroup(cmd)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}
