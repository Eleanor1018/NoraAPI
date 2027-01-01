//go:build darwin || linux

package textcli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The real CLI is the only MCP client. Use a synthetic profile, two loopback
// ports and the production bridge that waits for an independent client receipt.
func TestAntigravityOfflineCLIMCP(t *testing.T) {
	cli := os.Getenv("NORA_ANTIGRAVITY_OFFLINE_CLI")
	if cli == "" {
		t.Skip("point NORA_ANTIGRAVITY_OFFLINE_CLI at the agy executable to test")
	}
	if runtime.GOOS == "linux" {
		ifaces, err := net.Interfaces()
		_, dockerErr := os.Stat("/.dockerenv")
		if dockerErr != nil || os.Geteuid() == 0 || err != nil || len(ifaces) != 1 || ifaces[0].Flags&net.FlagLoopback == 0 {
			t.Fatal("run as non-root in a disposable Docker container with --network none")
		}
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("PATH", "/usr/bin:/bin")
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY"} {
		t.Setenv(name, "")
	}
	r := agyFixture(t)
	r.Binary = cli
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	s, err := r.openSession(agyOfflineModel)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	p := &agyMCPFixture{t: t, pending: make(chan struct{}), answer: make(chan string, 1)}
	server := httptest.NewServer(http.HandlerFunc(p.serveModel))
	defer server.Close()
	bridge := &agyMCP{tool: clientTool{Name: "mark", Description: "Test tool", Schema: json.RawMessage(`{"type":"object","properties":{"value":{"type":"string"}}}`)}, exchange: func(c turn.Call) (string, error) {
		if c.ID != "fixture-id" || c.Name != "mark" || c.Arguments != `{"value":"x"}` || p.calls.Add(1) != 1 {
			t.Error("wrong call")
			return "", turn.ErrToolBlocked
		}
		close(p.pending)
		select {
		case receipt := <-p.answer:
			p.receipt.Store(receipt)
			return receipt, nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}}
	stop, err := bridge.start(ctx, &s)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	i := slices.Index(s.args, "--settings")
	s.args[i+1] = strings.Replace(s.args[i+1], "{", `{"modelProvider":"gemini",`, 1)
	cmd := r.command(ctx, s.dir, append(s.env, "GEMINI_API_KEY=offline-fixture", "GOOGLE_GEMINI_BASE_URL="+server.URL), s.args)
	if runtime.GOOS == "darwin" {
		i := slices.Index(cmd.Args, "-p")
		if cmd.Path != "/usr/bin/sandbox-exec" || i < 0 || i+1 >= len(cmd.Args) {
			t.Fatal("missing agy sandbox")
		}
		cmd.Args[i+1] += fmt.Sprintf(`
(deny network*)
(allow network-bind network-inbound (local tcp "localhost:*"))
(allow network-outbound (remote tcp "localhost:%d"))
(allow network-outbound (remote tcp "localhost:%s"))
(deny mach-lookup)
(deny file-read-data file-write* (subpath "/Users"))
(allow file-read-data (literal (param "AGY")))
`, server.Listener.Addr().(*net.TCPAddr).Port, strings.Split(bridge.host, ":")[1])
	}
	cmd.Stdin = bytes.NewReader(agyInput([]byte("offline-prompt")))
	var stdout probeBuffer
	cmd.Stdout = &stdout
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cancel()
		cleanupGroup(cmd)
		if cmd.ProcessState == nil {
			_ = cmd.Wait()
		}
	}()
	select {
	case <-p.pending:
	case <-ctx.Done():
		t.Fatal("CLI failed to reach MCP")
	}

	if p.requests.Load() != 1 {
		t.Fatal("CLI continued before the client responded")
	}
	receipt := rand.Text()
	p.answer <- receipt
	if err := cmd.Wait(); err != nil || p.requests.Load() != 2 || p.calls.Load() != 1 {
		t.Fatalf("CLI err=%v model requests=%d MCP calls=%d", err, p.requests.Load(), p.calls.Load())
	}
	out := stdout.data.Bytes()
	if bytes.Contains(out, []byte("fixture-id")) || !bytes.Contains(out, []byte(`"output":"`+receipt+`"`)) {
		t.Fatal("recheck stdout ID visibility and tool result")
	}
	a := newAgyStream(bytes.NewReader(out), s.model)
	a.bridge = bridge
	var text string
	if _, err := a.next(func(e turn.Event) error { text += e.Delta; return nil }); err != nil || text != "after\n" {
		t.Fatal("tool stream did not resume", err)
	}
	lines := bytes.Split(bytes.TrimSpace(out), []byte{'\n'})
	var terminal agyEvent
	if json.Unmarshal(lines[len(lines)-1], &terminal) != nil || terminal.Event != "result" || terminal.Result.Status != "SUCCESS" || terminal.Result.Turns != 1 || terminal.Result.Response != "before\nafter\n" {
		t.Fatal("unexpected terminal result or visible text")
	}
}

type agyMCPFixture struct {
	t *testing.T

	requests, calls atomic.Int32
	pending         chan struct{}
	answer          chan string
	receipt         atomic.Value
}

func (p *agyMCPFixture) serveModel(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Tools    []struct{ FunctionDeclarations []struct{ Name string } }
		Contents []struct {
			Parts []struct {
				FunctionResponse struct {
					ID, Name string
					Response struct{ Output string }
				}
			}
		}
	}
	if r.Header.Get("X-Nora-Session") != "" || json.NewDecoder(r.Body).Decode(&req) != nil {
		p.t.Error("invalid model request")
		return
	}
	var names []string
	for _, group := range req.Tools {
		for _, f := range group.FunctionDeclarations {
			names = append(names, f.Name)
		}
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"call_mcp_tool", "list_resources", "manage_task", "read_resource"}) {
		p.t.Error("unexpected model tool declarations")
	}
	var parts string
	switch p.requests.Add(1) {
	case 1:
		parts = `{"text":"before"},{"functionCall":{"id":"fixture-id","name":"call_mcp_tool","args":{"ServerName":"nora","ToolName":"mark","Arguments":{"value":"x"}}}}`
	case 2:
		if len(req.Contents) != 3 || len(req.Contents[2].Parts) != 1 {
			p.t.Error("missing function response")
			return
		}
		reply := req.Contents[2].Parts[0].FunctionResponse
		if reply.ID != "fixture-id" || reply.Name != "call_mcp_tool" || reply.Response.Output != p.receipt.Load() {
			p.t.Error("lost function ID or changed client receipt")
		}
		parts = `{"text":"after"}`
	default:
		p.t.Error("unexpected model retry")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprintf(w, `data: {"candidates":[{"content":{"role":"model","parts":[%s]},"finishReason":"STOP"}],"usageMetadata":{"cachedContentTokenCount":12,"promptTokenCount":20,"candidatesTokenCount":3,"totalTokenCount":23}}`+"\n\n", parts)
}
