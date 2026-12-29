package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// Count TCP peers serving actual generations on one loopback listener. These
// are properties of the pinned CLI's custom provider, not subscription traffic.
func TestOfflineLunaConnections(t *testing.T) {
	for _, tc := range []struct {
		wire, mode  string
		connections int
	}{
		{"http", "process", 3}, {"http", "thread", 3}, {"http", "continue", 3},
		{"websocket", "process", 3}, {"websocket", "thread", 3}, {"websocket", "continue", 1},
	} {
		t.Run(tc.wire+"/"+tc.mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
			defer cancel()
			peers := make(chan string, 3)
			runner := offlineLunaRunner(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/responses" || r.RemoteAddr == "" || r.Proto != "HTTP/1.1" ||
					(tc.wire == "websocket") != strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
					t.Error("unexpected transport or silent fallback")
					w.WriteHeader(400)
					return
				}
				record := func() {
					select {
					case peers <- r.RemoteAddr:
					default:
						t.Error("extra upstream generation")
					}
				}
				if tc.wire == "websocket" {
					lunaSocket(ctx, w, r, record)
					return
				}
				_, _ = io.Copy(io.Discard, r.Body)
				record()
				writeLunaSSE(w, lunaOutput("OK"))
			}))
			if tc.wire == "websocket" {
				runner.offlineArgs = append(runner.offlineArgs, "-c", "model_providers.fixture.supports_websockets=true")
			}
			if tc.mode == "process" {
				runner.slot = nil
			}
			q := turn.Request{Model: "gpt-5.6-luna"}
			for i := range 3 {
				want := "new"
				if i != 0 && tc.mode == "continue" {
					want = "continue"
					q.Input = append(q.Input, turn.TextMessage("assistant", "OK"))
				} else {
					q.Scope = fmt.Sprintf("%064x", i+1)
					q.Input = nil
				}
				q.Input = append(q.Input, turn.TextMessage("user", "Say OK"))
				var text strings.Builder
				var path telemetry.RunnerPath
				err := runner.Run(turn.WithPath(ctx, &path), q, func(e turn.Event) error {
					text.WriteString(e.Delta)
					return nil
				})
				if err != nil || text.String() != "OK" || path.ProcessReused != (i != 0 && tc.mode != "process") || path.Mode != want {
					t.Fatalf("turn %d: err=%v path=%+v", i+1, err, path)
				}
			}
			if len(peers) != 3 {
				t.Fatalf("got %d upstream requests", len(peers))
			}
			sockets := make(map[string]bool)
			for range 3 {
				sockets[<-peers] = true
			}
			if len(sockets) != tc.connections {
				t.Fatalf("3 generations used %d connections, want %d", len(sockets), tc.connections)
			}
		})
	}
}

func lunaSocket(ctx context.Context, w http.ResponseWriter, r *http.Request, record func()) {
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	for {
		var req struct {
			Type     string
			Generate *bool
		}
		if wsjson.Read(ctx, c, &req) != nil || req.Type != "response.create" {
			return
		}
		text := ""
		if req.Generate == nil || *req.Generate {
			record()
			text = "OK"
		}
		for _, event := range lunaOutput(text) {
			if wsjson.Write(ctx, c, event) != nil {
				return
			}
		}
	}
}

func writeLunaSSE(w http.ResponseWriter, events []object) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, e := range events {
		b, _ := json.Marshal(e)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e["type"], b)
	}
}

// An empty text here stands for a non-generating WebSocket handshake.
func lunaOutput(text string) []object {
	out := []object{}
	events := []object{{"type": "response.created", "response": object{"id": "resp_x", "status": "in_progress"}}}
	if text != "" {
		item := object{"type": "message", "role": "assistant", "id": "msg_x", "phase": "final_answer", "content": []object{{"type": "output_text", "text": text}}}
		out = append(out, item)
		events = append(events,
			object{"type": "response.output_item.added", "output_index": 0, "item": object{"type": "message", "role": "assistant", "id": "msg_x", "phase": "final_answer", "content": []object{}}},
			object{"type": "response.output_text.delta", "output_index": 0, "content_index": 0, "item_id": "msg_x", "delta": text},
			object{"type": "response.output_item.done", "output_index": 0, "item": item})
	}
	return append(events, object{"type": "response.completed", "response": object{"id": "resp_x", "status": "completed", "output": out}})
}
