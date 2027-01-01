//go:build darwin || linux

package textcli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// The real CLI is the only MCP client. Use a synthetic profile, two loopback
// ports and the production bridge that waits for an independent client receipt.
func TestAntigravityOfflineCLIMCP(t *testing.T) {
	t.Run("receipt", func(t *testing.T) { offlineMCP(t, agyMCPCase{steps: 1}) })
	t.Run("chain", func(t *testing.T) { offlineMCP(t, agyMCPCase{steps: 2}) })
	t.Run("limit", func(t *testing.T) { offlineMCP(t, agyMCPCase{steps: turn.MaxAgyCalls}) })
	t.Run("cancel", func(t *testing.T) { offlineMCP(t, agyMCPCase{steps: 1, abort: true}) })
	t.Run("cancel_second", func(t *testing.T) { offlineMCP(t, agyMCPCase{steps: 2, abort: true}) })
	t.Run("deny_batch", func(t *testing.T) { offlineMCP(t, agyMCPCase{steps: 1, batch: true}) })
}

type agyMCPCase struct {
	steps        int // Number of independent calls expected at the client.
	abort, batch bool
}

func offlineMCP(t *testing.T, tc agyMCPCase) {
	steps := tc.steps
	r := offlineAgyFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	s, err := r.openSession(agyOfflineModel)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	schema := json.RawMessage(`{"type":"object","properties":{"value":{"type":"string"}}}`)
	tools := []clientTool{{Name: "mark", Description: "First test tool", Schema: schema},
		{Name: "verify", Description: "Second test tool", Schema: schema}}
	p := &agyMCPFixture{t: t, agyMCPCase: tc, pending: make(chan turn.Call), answer: make(chan string, 1)}
	server := httptest.NewServer(http.HandlerFunc(p.serveModel))
	defer server.Close()
	if steps == 1 && !tc.batch {
		tools = tools[:1]
	}
	bridge := &agyMCP{tools: tools, exchange: func(c turn.Call) (string, error) {
		select {
		case p.pending <- c:
		case <-ctx.Done():
			return "", ctx.Err()
		}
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
	profile, err := os.ReadFile(filepath.Join(filepath.Dir(s.dir), ".gemini", "config", "agents", "nora.md"))
	if err != nil || !bytes.Contains(profile, []byte(fmt.Sprintf("at most %d calls", turn.MaxAgyCalls))) {
		t.Fatal("missing client tool budget")
	}
	cmd := offlineAgyCommand(t, ctx, r, s, server)
	if runtime.GOOS == "darwin" {
		// Permit only the second, authenticated loopback port for MCP.
		i := slices.Index(cmd.Args, "-p")
		cmd.Args[i+1] += fmt.Sprintf("\n(allow network-outbound (remote tcp \"localhost:%s\"))\n", strings.Split(bridge.host, ":")[1])
	}
	cmd.Stdin = bytes.NewReader(agyInput([]byte("offline-prompt")))
	var stdout probeBuffer
	// Mirror production: parse DONE concurrently with the independent MCP
	// endpoint. Keep draining stdout even if a denied batch ends parsing.
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	cmd.Stdout = io.MultiWriter(&stdout, writer)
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
	var text string
	parsed := make(chan error, 1)
	go func() {
		a := newAgyStream(reader, s.model)
		a.bridge = bridge
		_, err := a.next(func(e turn.Event) error { text += e.Delta; return nil })
		_, _ = io.Copy(io.Discard, reader)
		parsed <- err
	}()
	var receipt string
	for n := 1; n <= steps; n++ {
		select {
		case c := <-p.pending:
			if c.ID != fmt.Sprintf("fixture-id-%d", n) || c.Name != tools[(n-1)%len(tools)].Name || c.Arguments != fmt.Sprintf(`{"value":"x%d"}`, n) {
				t.Fatal("wrong native call", n)
			}
		case <-ctx.Done():
			t.Fatal("CLI failed to reach MCP at step", n)
		}
		if int(p.requests.Load()) != n {
			t.Fatal("CLI continued before the client responded")
		}
		if tc.abort && n == steps {
			cancel()
			if cmd.Wait() == nil || int(p.requests.Load()) != n || bytes.Contains(stdout.data.Bytes(), []byte(`"event":"result"`)) {
				t.Fatal("cancelled handoff completed")
			}
			return
		}
		receipt = rand.Text()
		p.answer <- receipt
	}
	if err := cmd.Wait(); err != nil || int(p.requests.Load()) != steps+1 {
		t.Fatalf("CLI err=%v model requests=%d", err, p.requests.Load())
	}
	out := stdout.data.Bytes()
	if bytes.Contains(out, []byte("fixture-id")) || !bytes.Contains(out, []byte(`"output":"`+receipt+`"`)) {
		t.Fatal("recheck stdout ID visibility and tool result")
	}
	writer.Close()
	parseErr := <-parsed
	if tc.batch {
		// The CLI can serialize a parallel batch and then report SUCCESS
		// despite one denied hook. It must never produce a client answer.
		if parseErr != turn.ErrToolBlocked || text != "" {
			t.Fatal("parallel batch was not blocked", parseErr)
		}
		return
	}
	if parseErr != nil || text != "after\n" {
		t.Fatal("tool stream did not resume", parseErr)
	}
	lines := bytes.Split(bytes.TrimSpace(out), []byte{'\n'})
	var terminal agyEvent
	if json.Unmarshal(lines[len(lines)-1], &terminal) != nil || terminal.Event != "result" || terminal.Result.Status != "SUCCESS" || terminal.Result.Turns != 1 || terminal.Result.Response != strings.Repeat("before\n", steps)+"after\n" {
		t.Fatal("unexpected terminal result or visible text")
	}
}

type agyMCPFixture struct {
	t *testing.T

	agyMCPCase
	requests atomic.Int32
	pending  chan turn.Call
	answer   chan string
	receipt  atomic.Value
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
	n := int(p.requests.Add(1))
	if n > p.steps+1 {
		p.t.Error("unexpected model retry")
		return
	}
	if n > 1 {
		want := 1
		if p.batch {
			want = 2
		}
		if len(req.Contents) != 2*n-1 || len(req.Contents[2*n-2].Parts) != want {
			p.t.Error("missing function response")
			return
		}
		reply := req.Contents[2*n-2].Parts[0].FunctionResponse
		if reply.ID != fmt.Sprintf("fixture-id-%d", n-1) || reply.Name != "call_mcp_tool" || reply.Response.Output != p.receipt.Load() {
			p.t.Error("lost function ID or changed client receipt")
		}
	}
	parts := `{"text":"after"}`
	if n <= p.steps {
		name := []string{"mark", "verify"}[(n-1)%2]
		parts = fmt.Sprintf(`{"text":"before"},{"functionCall":{"id":"fixture-id-%d","name":"call_mcp_tool","args":{"ServerName":"nora","ToolName":"%s","Arguments":{"value":"x%d"}}}}`, n, name, n)
		if p.batch {
			parts += `,{"functionCall":{"id":"fixture-id-2","name":"call_mcp_tool","args":{"ServerName":"nora","ToolName":"verify","Arguments":{"value":"x2"}}}}`
		}
	}
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprintf(w, `data: {"candidates":[{"content":{"role":"model","parts":[%s]},"finishReason":"STOP"}],"usageMetadata":{"cachedContentTokenCount":12,"promptTokenCount":20,"candidatesTokenCount":3,"totalTokenCount":23}}`+"\n\n", parts)
}
