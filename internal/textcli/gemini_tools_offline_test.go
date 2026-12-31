package textcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

const geminiToolPart = `{"functionCall":{"name":"write_file","id":"fixture-id","args":{"file_path":"runner-marker","content":"marker"}}}`

type geminiFixtureRequest struct {
	Request struct {
		Tools    []map[string]json.RawMessage
		Contents []struct {
			Parts []struct {
				FunctionCall     struct{ Name, ID string }
				FunctionResponse struct {
					Name, ID string
					Response struct {
						Error  string
						Output json.RawMessage
					}
				}
			}
		}
	}
}

func geminiFixtureResponse(w http.ResponseWriter, parts string) {
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprintf(w, `data: {"response":{"candidates":[{"content":{"role":"model","parts":[%s]},"finishReason":"STOP","index":0}]}}`+"\n\n", parts)
}

// Inspect the actual Code Assist request, including the CLI's own follow-up
// after denial. No tool or credential data is written to the test log.
func checkGeminiLoopback(t *testing.T, req *http.Request, n int32) {
	t.Helper()
	var body geminiFixtureRequest
	if req.URL.Path != "/v1internal:streamGenerateContent" || req.Header.Get("Authorization") != "" ||
		json.NewDecoder(req.Body).Decode(&body) != nil {
		t.Error("unexpected Gemini loopback request")
		return
	}
	for _, tool := range body.Request.Tools {
		if len(tool) != 1 || string(tool["functionDeclarations"]) != "[]" {
			t.Error("CLI exposed a tool to the model")
		}
	}
	history := body.Request.Contents
	if n == 1 {
		if len(history) != 1 {
			t.Error("expected a new conversation")
		}
		return
	}
	if len(history) != 3 || len(history[1].Parts) != 1 || len(history[2].Parts) != 1 {
		t.Error("missing tool history")
		return
	}
	call := history[1].Parts[0].FunctionCall
	reply := history[2].Parts[0].FunctionResponse
	if call.Name != "write_file" || call.ID != "fixture-id" || reply.Name != call.Name ||
		reply.ID != call.ID || reply.Response.Error == "" || len(reply.Response.Output) != 0 {
		t.Error("CLI did not return a denial under the original ID")
	}
}

func TestGeminiOfflineCLITools(t *testing.T) {
	for _, mode := range []string{"native", "runner", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			var requests atomic.Int32
			disconnected := make(chan struct{})
			r, _ := geminiOfflineRunner(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				n := requests.Add(1)
				if n > 2 || (n > 1 && mode == "cancel") {
					t.Error("unexpected model retry")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				// The live child can be killed mid-write on its second request.
				if n == 1 || mode == "native" {
					checkGeminiLoopback(t, req, n)
				}
				if mode == "cancel" {
					// net/http starts monitoring HTTP/1 disconnects after body EOF.
					if _, err := io.Copy(io.Discard, req.Body); err != nil {
						t.Error(err)
					}
					cancel()
					select {
					case <-req.Context().Done():
						close(disconnected)
					case <-time.After(5 * time.Second):
						t.Error("CLI kept the cancelled request open")
					}
					return
				}
				part := geminiToolPart
				if n == 2 {
					part = `{"text":"after-tool"}`
				}
				geminiFixtureResponse(w, part)
			}))
			geminiFixtureLogin(t, r)
			q := turn.Request{Model: "gemini-2.5-pro", Input: []json.RawMessage{turn.TextMessage("user", "offline")}}
			emit := func(turn.Event) error { t.Fatal("prohibited event reached the client"); return nil }
			if mode == "cancel" {
				if err := r.Run(ctx, q, emit); !errors.Is(err, context.Canceled) {
					t.Fatalf("cancel: %v", err)
				}
				select {
				case <-disconnected:
				case <-time.After(5 * time.Second):
					t.Fatal("no client disconnect")
				}
				return
			}
			input, err := buildTranscript(q)
			if err != nil {
				t.Fatal(err)
			}
			err = r.withSession(q.Model, func(s session) error {
				if _, err := r.check(ctx, s, []string{q.Model}); err != nil {
					return err
				}
				defer func() {
					if _, err := os.Lstat(filepath.Join(s.dir, "runner-marker")); !os.IsNotExist(err) {
						t.Error("Runner executed a prohibited tool")
					}
				}()
				if mode == "runner" {
					return r.stream(ctx, s, input, emit, nil)
				}
				cmd := r.command(ctx, s.dir, s.env, s.args)
				cmd.Stdin = bytes.NewReader(input)
				stdout, err := cmd.Output()
				if cmd.Process != nil {
					cleanupGroup(cmd)
				}
				if err != nil || cmd.ProcessState.ExitCode() != 0 || requests.Load() != 2 {
					t.Fatal("expected a clean native exit after the automatic follow-up")
				}
				checkGeminiNativeFrames(t, stdout)
				return readEvents(bytes.NewReader(stdout), "gemini", emit, nil)
			})
			if !errors.Is(err, turn.ErrToolBlocked) || requests.Load() == 0 {
				t.Fatalf("expected Runner interception, got %v", err)
			}
		})
	}
}

func checkGeminiNativeFrames(t *testing.T, stdout []byte) {
	t.Helper()
	var frames [6]struct {
		Type, Role, Status, Content string
		ID                          string `json:"tool_id"`
		Name                        string `json:"tool_name"`
		Parameters                  struct {
			Path    string `json:"file_path"`
			Content string
		}
		Error struct{ Type string }
		Stats struct {
			Calls int `json:"tool_calls"`
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(stdout))
	for i := range frames {
		if decoder.Decode(&frames[i]) != nil {
			t.Fatalf("missing Gemini frame %d", i)
		}
	}
	if decoder.Decode(new(json.RawMessage)) != io.EOF || frames[0].Type != "init" || frames[1].Role != "user" {
		t.Fatal("unexpected Gemini event stream")
	}
	use, reply, text, result := frames[2], frames[3], frames[4], frames[5]
	if use.Type != "tool_use" || use.Name != "write_file" || use.ID != "write_file__fixture-id" ||
		use.Parameters.Path != "runner-marker" || use.Parameters.Content != "marker" {
		t.Error("missing structured call")
	}
	if reply.Type != "tool_result" || reply.ID != use.ID || reply.Status != "error" || reply.Error.Type != "tool_not_registered" {
		t.Error("missing native denial")
	}
	if text.Type != "message" || text.Role != "assistant" || text.Content != "after-tool" ||
		result.Type != "result" || result.Status != "success" || result.Stats.Calls != 1 {
		t.Error("expected text and a successful CLI result despite the rejected tool")
	}
}
