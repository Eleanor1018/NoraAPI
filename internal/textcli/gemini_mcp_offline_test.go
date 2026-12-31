package textcli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	geminiMCPName = "mcp_fixture_mark"
	geminiMCPID   = geminiMCPName + "__fixture-id"
)

// This exception exists only in the offline test. Leave core tools empty,
// keep the wildcard deny rule and permit one inert fixture RPC on loopback.
func configureGeminiMCP(t *testing.T, s session, endpoint string) []string {
	t.Helper()
	home := filepath.Dir(s.dir)
	settings := filepath.Join(home, ".gemini", "settings.json")
	data, err := os.ReadFile(settings)
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.Replace(data, []byte(`"mcp":{"enabled":false}`), []byte(`"mcp":{"enabled":true}`), 1)
	server := fmt.Sprintf(`"mcpServers":{"fixture":{"type":"http","url":%q,"includeTools":["mark"]}},`, endpoint+"/mcp")
	data = bytes.Replace(data, []byte(`"advanced":`), []byte(server+`"advanced":`), 1)
	if err := os.WriteFile(settings, data, 0600); err != nil {
		t.Fatal(err)
	}
	policy := filepath.Join(home, "fixture.toml")
	if err := os.WriteFile(policy, []byte(`[[rule]]
mcpName = "fixture"
toolName = "mark"
decision = "allow"
priority = 999
`), 0600); err != nil {
		t.Fatal(err)
	}
	return append(s.args, "--admin-policy", policy)
}

type geminiMCPProbe struct {
	t                     *testing.T
	ids                   []string
	requests, calls       atomic.Int32
	pending, disconnected chan struct{}
	answer                chan string
}

func (p *geminiMCPProbe) serveMCP(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var rpc struct {
		Method string
		ID     *int
		Params struct {
			ProtocolVersion, Name string
			Arguments             json.RawMessage
			Meta                  map[string]string `json:"_meta"`
		}
	}
	if json.NewDecoder(req.Body).Decode(&rpc) != nil || req.Header.Get("Authorization") != "" {
		p.t.Error("invalid fixture RPC")
		return
	}
	if rpc.Method == "notifications/initialized" && rpc.ID == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if rpc.ID == nil {
		p.t.Error("missing fixture RPC ID")
		return
	}
	var result string
	switch rpc.Method {
	case "initialize":
		result = fmt.Sprintf(`{"protocolVersion":%q,"capabilities":{"tools":{}},"serverInfo":{"name":"fixture","version":"1.0"}}`, rpc.Params.ProtocolVersion)
	case "tools/list":
		result = `{"tools":[{"name":"mark","description":"Fixture","inputSchema":{"type":"object","properties":{"value":{"type":"string"}},"required":["value"]}}]}`
	case "tools/call":
		token := rpc.Params.Meta["progressToken"]
		if p.calls.Add(1) != 1 || *rpc.ID != 2 || rpc.Params.Name != "mark" || string(rpc.Params.Arguments) != `{"value":"x"}` ||
			len(rpc.Params.Meta) != 1 || token == "" || strings.Contains(token, "fixture-id") {
			p.t.Error("unexpected MCP call or identifier mapping")
			return
		}
		if _, err := io.Copy(io.Discard, req.Body); err != nil {
			p.t.Error(err)
			return
		}
		close(p.pending)
		select {
		case reply := <-p.answer:
			result = fmt.Sprintf(`{"content":[{"type":"text","text":%q}]}`, reply)
		case <-req.Context().Done():
			close(p.disconnected)
			return
		}
	default:
		p.t.Error("unexpected MCP method")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":%s}`, *rpc.ID, result)
}

func (p *geminiMCPProbe) serveModel(w http.ResponseWriter, req *http.Request) {
	var body geminiFixtureRequest
	var declarations []struct{ Name string }
	if json.NewDecoder(req.Body).Decode(&body) != nil || len(body.Request.Tools) != 1 || len(body.Request.Tools[0]) != 1 ||
		json.Unmarshal(body.Request.Tools[0]["functionDeclarations"], &declarations) != nil ||
		len(declarations) != 1 || declarations[0].Name != geminiMCPName {
		p.t.Error("expected just the virtual MCP tool")
		return
	}
	switch p.requests.Add(1) {
	case 1:
		var parts []string
		for _, id := range p.ids {
			parts = append(parts, fmt.Sprintf(`{"functionCall":{"name":%q,"id":%q,"args":{"value":"x"}}}`, geminiMCPName, id))
		}
		geminiFixtureResponse(w, strings.Join(parts, ","))
	case 2:
		h := body.Request.Contents
		if len(h) != 3 || len(h[1].Parts) != len(p.ids) || len(h[2].Parts) != 1 {
			p.t.Error("unexpected number of calls or results")
			return
		}
		// The CLI strips the prefix even when it came from the model.
		for _, part := range h[1].Parts {
			if part.FunctionCall.Name != geminiMCPName || part.FunctionCall.ID != "fixture-id" {
				p.t.Error("recheck Gemini call ID normalization")
			}
		}
		reply := h[2].Parts[0].FunctionResponse
		if reply.Name != geminiMCPName || reply.ID != "fixture-id" || !bytes.Contains(reply.Response.Output, []byte("fixture-result")) {
			p.t.Error("unexpected MCP reply or upstream ID")
		}
		geminiFixtureResponse(w, `{"text":"after-client"}`)
	default:
		p.t.Error("unexpected model retry")
	}
}

func TestGeminiOfflineCLIMCP(t *testing.T) {
	for _, tc := range []struct {
		name string
		ids  []string
	}{
		{"ordinary", []string{"fixture-id"}},
		{"prefixed", []string{geminiMCPID}},
		{"collision", []string{"fixture-id", geminiMCPID}},
		{"cancel", []string{"fixture-id"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			p := geminiMCPProbe{
				t: t, ids: tc.ids, pending: make(chan struct{}),
				answer: make(chan string, 1), disconnected: make(chan struct{}),
			}
			mux := http.NewServeMux()
			mux.HandleFunc("/mcp", p.serveMCP)
			mux.HandleFunc("/v1internal:streamGenerateContent", p.serveModel)
			r, endpoint := geminiOfflineRunner(t, mux)
			geminiFixtureLogin(t, r)
			const model = "gemini-2.5-pro"
			s, err := r.openSession(model)
			if err != nil {
				t.Fatal(err)
			}
			defer s.close()
			if _, err := r.check(ctx, s, []string{model}); err != nil {
				t.Fatal(err)
			}
			cmd := r.command(ctx, s.dir, s.env, configureGeminiMCP(t, s, endpoint))
			cmd.Stdin = strings.NewReader("offline")
			out, err := cmd.StdoutPipe()
			if err != nil || cmd.Start() != nil {
				t.Fatal("could not start Gemini fixture")
			}
			defer func() {
				cleanupGroup(cmd)
				if cmd.ProcessState == nil {
					_ = cmd.Wait()
				}
			}()
			clientMarker := filepath.Join(filepath.Dir(r.Binary), "client", "marker")
			uses, results, success := 0, 0, false
			scanner, _ := streamScanner(out)
			for scanner.Scan() {
				var f struct {
					Type, Status string
					ID           string `json:"tool_id"`
					Name         string `json:"tool_name"`
					Parameters   json.RawMessage
				}
				if json.Unmarshal(scanner.Bytes(), &f) != nil {
					t.Fatal("invalid CLI frame")
				}
				switch f.Type {
				case "tool_use":
					uses++
					if uses > len(tc.ids) || f.Name != geminiMCPName || f.ID != geminiMCPID || string(f.Parameters) != `{"value":"x"}` {
						t.Fatal("unexpected CLI tool ID or parameters")
					}
					if uses < len(tc.ids) {
						continue
					}
					select {
					case <-p.pending:
					case <-ctx.Done():
						t.Fatal("missing pending MCP call")
					}
					if p.requests.Load() != 1 {
						t.Fatal("CLI continued before the client answered")
					}
					// Only the ordinary case models approval. The counterexamples
					// return inert data without running a client operation.
					switch tc.name {
					case "cancel":
						cancel()
					case "ordinary":
						if err := os.WriteFile(clientMarker, []byte("fixture-result"), 0600); err != nil {
							t.Fatal(err)
						}
						value, err := os.ReadFile(clientMarker)
						if err != nil {
							t.Fatal(err)
						}
						p.answer <- string(value)
					default:
						p.answer <- "fixture-result"
					}
				case "tool_result":
					results++
					if f.ID != geminiMCPID || f.Status != "success" {
						t.Error("unexpected MCP result")
					}
				case "result":
					success = f.Status == "success"
				}
			}
			err = cmd.Wait()
			if _, err := os.Lstat(filepath.Join(s.dir, "marker")); !os.IsNotExist(err) {
				t.Error("Runner wrote the client marker")
			}
			if tc.name == "cancel" {
				select {
				case <-p.disconnected:
				case <-time.After(5 * time.Second):
					t.Fatal("cancelled MCP request did not disconnect")
				}
				if err == nil || success || results != 0 || p.requests.Load() != 1 {
					t.Error("continued after client cancellation")
				}
			} else if err != nil || scanner.Err() != nil || !success || uses != len(tc.ids) || results != 1 || p.calls.Load() != 1 || p.requests.Load() != 2 {
				t.Fatal("unexpected Gemini MCP outcome")
			}
		})
	}
}
