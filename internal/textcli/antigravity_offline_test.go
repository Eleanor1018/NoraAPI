//go:build darwin || linux

package textcli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

const agyOfflineModel = "gemini-4-neon-high"

// Run agy with a synthetic profile and only loopback networking.
// macOS uses a sandbox policy. Linux requires an isolated Docker network.
func offlineAgyFixture(t *testing.T) Runner {
	t.Helper()
	cli := os.Getenv("NORA_ANTIGRAVITY_OFFLINE_CLI")
	if cli == "" {
		t.Skip("point NORA_ANTIGRAVITY_OFFLINE_CLI at the agy executable to test")
	}
	if runtime.GOOS == "linux" {
		if _, err := os.Stat("/.dockerenv"); err != nil || os.Geteuid() == 0 {
			t.Fatal("run this probe as non-root inside a disposable Docker container")
		}
		ifaces, err := net.Interfaces()
		if err != nil || len(ifaces) != 1 || ifaces[0].Flags&net.FlagLoopback == 0 {
			t.Fatal("run this probe with --network none")
		}
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("PATH", "/usr/bin:/bin")
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY"} {
		t.Setenv(k, "")
	}
	r := agyFixture(t)
	r.Binary = cli
	return r
}

func TestAntigravityOfflineCLI(t *testing.T) {
	r := offlineAgyFixture(t)
	const call = `{"functionCall":{"id":"offline-call-id","name":"manage_task","args":{"Action":"list"}}}`
	const denied = "tool call denied by pre-tool hook: text only"
	for _, tc := range []struct {
		name, part, denied, text string
	}{
		{"text", `{"text":"offline-response"}`, "", "offline-response"},
		{"quoted_call", `{"text":"{\"functionCall\":{\"name\":\"client_read\"}}"}`, "", `{"functionCall":{"name":"client_read"}}`},
		{"cancel", "", "", ""},
		{"manage_task", `{"functionCall":{"name":"manage_task","args":{"Action":"list"}}}`, denied, ""},
		{"mixed", `{"text":"partial"},` + call, denied, "partial"},
		{"duplicate_id", call + "," + call, denied, ""},
		{"client_read", `{"functionCall":{"id":"offline-call-id","name":"client_read","args":{}}}`, `unknown tool: \"client_read\"`, ""},
		{"read_file", `{"functionCall":{"name":"read_file","args":{"Path":"/offline-witness"}}}`, `unknown tool: \"read_file\"`, ""},
		{"run_command", `{"functionCall":{"name":"run_command","args":{"CommandLine":"printf unexpected > runner-witness","toolSummary":"Test command","WaitMsBeforeAsync":500}}}`, `unknown tool: \"run_command\"`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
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
					t.Error("unexpected tool declarations")
				}
				w.Header().Set("Content-Type", "text/event-stream")
				if tc.name == "cancel" {
					w.(http.Flusher).Flush()
					cancel()
					select {
					case <-req.Context().Done():
					case <-time.After(4 * time.Second):
						t.Error("cancelled CLI did not drop the model connection")
					}
					return
				}
				fmt.Fprintf(w, `data: {"candidates":[{"content":{"role":"model","parts":[%s]},"finishReason":"STOP"}],"usageMetadata":{"cachedContentTokenCount":12,"promptTokenCount":20,"candidatesTokenCount":3,"totalTokenCount":23}}`+"\n\n", tc.part)
			}))
			defer server.Close()

			out, err := runOfflineAgy(t, ctx, r, server, tc.name == "duplicate_id")
			if requests.Load() != 1 {
				t.Fatalf("got %d model calls, want one", requests.Load())
			}
			if tc.name == "cancel" {
				if !errors.Is(err, context.Canceled) || bytes.Contains(out, []byte(`"event":"result"`)) {
					t.Fatal("offline CLI did not terminate on cancellation")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var text string
			var total, input, cached int64
			err = readAgyStream(bytes.NewReader(out), agyOfflineModel, func(e turn.Event) error {
				if e.Call != nil || (tc.denied != "" && e.Usage != nil) {
					t.Fatal("unexpected tool or terminal usage on a blocked turn")
				}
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
			if strings.TrimSpace(text) != tc.text {
				t.Fatal("unexpected visible text")
			}
			if tc.denied == "" {
				if err != nil || total != 23 || input != 20 || cached != 12 {
					t.Fatalf("input=%d cached=%d total=%d err=%v", input, cached, total, err)
				}
				return
			}
			// The CLI can report SUCCESS after a blocked tool. Check both
			// pre-execution denial and rejection by the production parser.
			if !bytes.Contains(out, []byte(tc.denied)) || !errors.Is(err, turn.ErrToolBlocked) {
				t.Fatalf("missing denial or wrong tool outcome: %v", err)
			}
			var terminal agyEvent
			lines := bytes.Split(bytes.TrimSpace(out), []byte{'\n'})
			if json.Unmarshal(lines[len(lines)-1], &terminal) != nil || terminal.Event != "result" || terminal.Result.Status != "SUCCESS" || strings.TrimSpace(terminal.Result.Response) != tc.text {
				t.Fatal("unexpected CLI terminal event after denial")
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

func offlineAgyCommand(t *testing.T, ctx context.Context, r Runner, s session, server *httptest.Server) *exec.Cmd {
	t.Helper()
	i := slices.Index(s.args, "--settings")
	var settings map[string]any
	if i < 0 || i+1 >= len(s.args) || json.Unmarshal([]byte(s.args[i+1]), &settings) != nil {
		t.Fatal("missing agy settings")
	}
	settings["modelProvider"] = "gemini"
	data, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	s.args[i+1] = string(data)
	s.env = append(s.env, "GEMINI_API_KEY=offline-fixture", "GOOGLE_GEMINI_BASE_URL="+server.URL)
	cmd := r.command(ctx, s.dir, s.env, s.args)
	if runtime.GOOS == "darwin" {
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
	}
	return cmd
}

func runOfflineAgy(t *testing.T, ctx context.Context, r Runner, server *httptest.Server, probeID bool) ([]byte, error) {
	t.Helper()
	var out []byte
	var home string
	err := r.withSession(agyOfflineModel, func(s session) error {
		home = filepath.Dir(s.dir)
		cmd := offlineAgyCommand(t, ctx, r, s, server)
		input := agyInput([]byte("offline-prompt"))
		var checkIDs func()
		if probeID {
			checkIDs = observeAgyHook(t, home)
			// A negative probe only. Runner never sends speculative frames.
			input = append(input, []byte(`{"event":"tool_result","tool_result":{"id":"offline-call-id","result":"offline-client-data"}}`+"\n")...)
		}
		cmd.Stdin = bytes.NewReader(input)
		var stderr probeBuffer
		cmd.Stderr = &stderr
		var err error
		out, err = cmd.Output()
		if cmd.Process != nil {
			cleanupGroup(cmd)
		}
		if _, err := os.Lstat(filepath.Join(s.dir, "runner-witness")); !os.IsNotExist(err) {
			t.Fatal("runner-side command witness present or unreadable")
		}
		if ctx.Err() != nil && err != nil && cmd.ProcessState != nil && !cmd.ProcessState.Success() {
			return ctx.Err()
		}
		if err != nil || cmd.ProcessState.ExitCode() != 0 {
			t.Fatal("offline CLI did not exit cleanly")
		}
		if probeID {
			checkIDs()
			if bytes.Contains(out, []byte("offline-call-id")) || !bytes.Contains(stderr.data.Bytes(), []byte(`ignoring unsupported stream input message event "tool_result"`)) {
				t.Fatal("recheck CLI call ID and result forwarding support")
			}
		}
		return nil
	})
	if home != "" {
		if _, statErr := os.Stat(home); !os.IsNotExist(statErr) {
			t.Fatal("offline CLI workspace not released")
		}
	}
	return out, err
}

// Observe the synthetic hook input through a private pipe. Preserve the deny
// decision, never write payloads to disk and keep the other cases unmodified.
func observeAgyHook(t *testing.T, home string) func() {
	t.Helper()
	path := filepath.Join(home, "hook.fifo")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	fd, err := syscall.Open(path, syscall.O_RDWR|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Close(fd) })
	hooks := strings.Replace(agyHooks, `"command":"printf`, `"command":"IFS= read -r hook || :; printf '%s\\n' \"$hook\" > \"$HOME/hook.fifo\"; printf`, 1)
	if hooks == agyHooks || os.WriteFile(filepath.Join(home, ".gemini", "config", "hooks.json"), []byte(hooks), 0600) != nil {
		t.Fatal("failed to instrument the offline pre-tool hook")
	}
	return func() {
		t.Helper()
		buf := make([]byte, 16<<10)
		n, err := syscall.Read(fd, buf)
		if err != nil || n <= 0 || n == len(buf) {
			t.Fatal("missing or oversized offline hook payload")
		}
		lines := bytes.Split(bytes.TrimSpace(buf[:n]), []byte{'\n'})
		if len(lines) != 2 {
			t.Fatalf("got %d pre-tool events, want two", len(lines))
		}
		for _, line := range lines {
			var event struct {
				ToolCall struct {
					ID, Name string
					Args     struct{ Action string }
				}
			}
			if json.Unmarshal(line, &event) != nil || event.ToolCall.ID != "offline-call-id" || event.ToolCall.Name != "manage_task" || event.ToolCall.Args.Action != "list" {
				t.Fatal("hook did not surface the repeated synthetic call")
			}
		}
	}
}

// Exercise the real CLI's retained history and cumulative counters against
// synthetic loopback responses. No account login or vendor endpoint is used.
func TestAntigravityOfflineContinuation(t *testing.T) {
	r := offlineAgyFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		n := requests.Add(1)
		if n > 2 || req.Method != "POST" || req.URL.Path != "/v1beta/models/gemini-4-neon:streamGenerateContent" {
			t.Error("unexpected model request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var body struct{ Contents json.RawMessage }
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		for _, token := range []string{"offline-origin", "offline-rule", transcriptTask} {
			if bytes.Count(body.Contents, []byte(token)) != 1 {
				t.Errorf("turn %d missing or repeated original context: %s", n, token)
			}
		}
		for _, token := range []string{"offline-answer", "offline-next"} {
			if bytes.Count(body.Contents, []byte(token)) != int(n)-1 {
				t.Errorf("turn %d unexpected count for %s", n, token)
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, `data: {"candidates":[{"content":{"role":"model","parts":[{"text":"offline-answer"}]},"finishReason":"STOP"}],"usageMetadata":{"cachedContentTokenCount":%d,"promptTokenCount":%d,"candidatesTokenCount":3,"totalTokenCount":%d}}`+"\n\n", 12*n, 20*n, 20*n+3)
	}))
	defer server.Close()
	err := r.withSession(agyOfflineModel, func(s session) error {
		cmd := offlineAgyCommand(t, ctx, r, s, server)
		in, err := cmd.StdinPipe()
		if err != nil {
			return err
		}
		out, err := cmd.StdoutPipe()
		if err != nil {
			return err
		}
		if err := cmd.Start(); err != nil {
			return err
		}
		defer func() {
			cancel()
			_ = in.Close()
			_ = cmd.Wait()
			cleanupGroup(cmd)
		}()
		stream := newAgyStream(out, agyOfflineModel)
		q := agyQuestion()
		q.Model, q.Instructions = agyOfflineModel, "offline-rule"
		q.Input[0] = turn.TextMessage("user", "offline-origin")
		var prev agyCheckpoint
		for i := int64(1); i <= 2; i++ {
			prompt, err := prev.prepare(q)
			if err != nil || prompt.reuse != (i == 2) {
				t.Fatal("wrong input path", err)
			}
			if _, err := in.Write(agyInput(prompt.input)); err != nil {
				return err
			}
			var input, cached, total int64
			reply, err := stream.next(func(e turn.Event) error {
				if u := e.Usage; u != nil && u.Input != nil && u.Cached != nil && u.Total != nil {
					input, cached, total = *u.Input, *u.Cached, *u.Total
				}
				return nil
			})
			if err != nil || strings.TrimSpace(reply) != "offline-answer" || input != 20*i || cached != 12*i || total != 20*i+3 {
				t.Fatalf("turn %d input=%d cached=%d total=%d err=%v", i, input, cached, total, err)
			}
			prev = prompt.next
			prev.reply = sha256.Sum256([]byte(reply))
			q.Input = append(q.Input, turn.TextMessage("assistant", reply), turn.TextMessage("user", "offline-next"))
		}
		return nil
	})
	if err != nil || requests.Load() != 2 {
		t.Fatal("unexpected number of offline requests", requests.Load(), err)
	}
}
