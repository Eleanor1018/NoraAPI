//go:build darwin

package textcli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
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

// The two calls have separate request lifetimes. Only the client handles
// the file, and the marker is generated after the first call has returned.
func TestClaudeSDKOfflineHandoff(t *testing.T) {
	for _, mode := range []string{"resume", "changed-account", "close"} {
		t.Run(mode, func(t *testing.T) { offlineClaudeHandoff(t, mode) })
	}
}

func offlineClaudeHandoff(t *testing.T, mode string) {
	clientFile := filepath.Join(t.TempDir(), "client-only")
	var hits atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		var req struct {
			Tools    []struct{ Name string }
			Messages []struct {
				Role    string
				Content json.RawMessage
			}
		}
		if err != nil || r.URL.Path != "/v1/messages" || r.Header.Get("Authorization") != "Bearer "+sdkFakeKey || r.Header.Get("X-Api-Key") != "" ||
			!bytes.Contains(raw, []byte("FIXTURE_INPUT")) || json.Unmarshal(raw, &req) != nil || len(req.Tools) != 1 ||
			req.Tools[0].Name != sdkName || len(req.Messages) == 0 {
			t.Error("unexpected request or tool inventory")
			w.WriteHeader(400)
			return
		}
		hit := hits.Add(1)
		switch hit {
		case 1:
			if _, err := os.Stat(clientFile); !os.IsNotExist(err) {
				t.Error("client marker already exists")
			}
		case 2:
			data, err := os.ReadFile(clientFile)
			last := req.Messages[len(req.Messages)-1]
			var blocks []struct {
				Type    string
				ID      string `json:"tool_use_id"`
				Error   bool   `json:"is_error"`
				Content []messageText
			}
			if err != nil || len(data) == 0 || last.Role != "user" || json.Unmarshal(last.Content, &blocks) != nil || len(blocks) != 1 ||
				blocks[0].Type != "tool_result" || blocks[0].ID != "toolu_fixture" || blocks[0].Error ||
				!claudeWireResult(blocks[0].Content, string(data)) {
				t.Error("client result missing or changed")
			}
		default:
			t.Error("replayed inference")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		claudeOfflineSSE(w, "success", "", hit)
	}))
	defer origin.Close()
	r := offlineClaude(t, origin.URL, false).WithClaudeSDK()
	defer r.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	q := turn.Request{Scope: strings.Repeat("a", 64), Model: sdkModel, Input: []json.RawMessage{turn.TextMessage("user", "FIXTURE_INPUT")},
		Tools: []json.RawMessage{json.RawMessage(sdkDeclaration)}}
	var call turn.Call
	var calls int
	var text string
	emit := func(e turn.Event) error {
		if e.Call != nil {
			calls++
			call = *e.Call
		}
		text += e.Delta
		return nil
	}
	first, endFirst := context.WithCancel(ctx)
	err := r.RunObserved(first, q, emit, []string{sdkModel}, nil)
	endFirst()
	if err != nil || hits.Load() != 1 || calls != 1 || call.ID != "toolu_fixture" || call.Name != "client" ||
		call.Arguments != `{"value":"fixture"}` || text != "" {
		t.Fatalf("unexpected handoff: err=%v calls=%d requests=%d", err, calls, hits.Load())
	}
	other := q
	other.Scope = strings.Repeat("b", 64)
	if err := r.RunObserved(ctx, other, emit, []string{sdkModel}, nil); !errors.Is(err, turn.ErrBusy) || hits.Load() != 1 {
		t.Fatal("foreign conversation was not backpressured", err)
	}
	if mode == "close" {
		r.Close()
		s, err := r.openSession(sdkModel)
		if err != nil {
			t.Fatal("failed to reclaim suspended profile", err)
		}
		s.close()
		if hits.Load() != 1 {
			t.Fatal("resumed after close")
		}
		return
	}
	if err := os.WriteFile(clientFile, []byte(rand.Text()), 0600); err != nil {
		t.Fatal(err)
	}
	marker, err := os.ReadFile(clientFile)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := json.Marshal(map[string]string{"type": "function_call", "call_id": call.ID, "name": call.Name, "arguments": call.Arguments})
	result, _ := json.Marshal(map[string]string{"type": "function_call_output", "call_id": call.ID, "output": string(marker)})
	q.Input = append(q.Input, c, result)
	other.Input = q.Input
	if err := r.RunObserved(ctx, other, emit, []string{sdkModel}, nil); !errors.Is(err, turn.ErrInvalid) || hits.Load() != 1 {
		t.Fatal("foreign result was accepted", err)
	}
	if mode == "changed-account" {
		if err := os.WriteFile(filepath.Join(filepath.Dir(r.Binary), "account-changed"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		if err := r.RunObserved(ctx, q, emit, []string{sdkModel}, nil); !errors.Is(err, account.ErrMismatch) || calls != 1 || text != "" || hits.Load() != 1 {
			t.Fatalf("resumed after account change: err=%v requests=%d", err, hits.Load())
		}
		return
	}
	if err := r.RunObserved(ctx, q, emit, []string{sdkModel}, nil); err != nil || calls != 1 || text != "SDK_OK" || hits.Load() != 2 {
		t.Fatalf("unexpected continuation: err=%v calls=%d requests=%d", err, calls, hits.Load())
	}
	checks, err := os.ReadFile(filepath.Join(filepath.Dir(r.Binary), "checks"))
	if err != nil || strings.Count(string(checks), "checked\n") != 2 {
		t.Fatal("expected one identity check per request")
	}
	if err := r.RunObserved(ctx, q, emit, []string{sdkModel}, nil); !errors.Is(err, turn.ErrInvalid) || hits.Load() != 2 || text != "SDK_OK" || calls != 1 {
		t.Fatalf("unexpected replay: err=%v calls=%d requests=%d", err, calls, hits.Load())
	}
}

// The CLI confirms the exact result in its user frame. On the API wire
// 2.1.309 may append a newline and a separate system reminder. Match the
// whole first text block, never a substring of the request or a later block.
func claudeWireResult(parts []messageText, marker string) bool {
	switch len(parts) {
	case 1:
		return parts[0] == (messageText{"text", marker})
	case 2:
		reminder := strings.TrimSpace(parts[1].Text)
		return parts[0] == (messageText{"text", marker + "\n"}) && parts[1].Type == "text" &&
			strings.HasPrefix(reminder, "<system-reminder>") && strings.HasSuffix(reminder, "</system-reminder>")
	default:
		return false
	}
}
