package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
	"github.com/coder/websocket"
)

const createWS = `{"type":"response.create","model":"model","input":"private-input"}`
const directWS = `{"type":"response.create","model":"paid","input":"private-input"}`

func dialWS(t *testing.T, s *httptest.Server, key string) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, s.URL+"/v1/responses", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + key}, "Thread-Id": {"private-thread"}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.CloseNow() })
	return c
}

func wsWrite(t *testing.T, c *websocket.Conn, msg string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := c.Write(ctx, websocket.MessageText, []byte(msg)); err != nil {
		t.Fatal(err)
	}
}

func wsRead(t *testing.T, c *websocket.Conn, want string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	kind, b, err := c.Read(ctx)
	if err != nil || kind != websocket.MessageText || !json.Valid(b) || !strings.Contains(string(b), want) {
		t.Fatalf("expected %s, received %.200s, err=%v", want, b, err)
	}
	return string(b)
}

func TestSocketTurns(t *testing.T) {
	tokens(t)
	upstream := httptest.NewServer(worker.Handler(worker.Identity{ID: "pod", Seat: "s", Model: "model"}, os.Getenv("SECRET"), usageRunner{}))
	defer upstream.Close()
	g, err := Load(strings.NewReader(strings.Replace(config, "http://localhost:9000", upstream.URL, 1)))
	if err != nil {
		t.Fatal(err)
	}
	g.pool.Observe("pod", true)
	h := g.Handler(nil)
	s := httptest.NewServer(h)
	defer s.Close()
	for _, key := range []string{"SECRET", "ADMIN", "invalid"} {
		c, resp, err := websocket.Dial(t.Context(), s.URL+"/v1/responses", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + os.Getenv(key)}}})
		if err == nil || c != nil || resp == nil || resp.StatusCode != 401 {
			t.Fatal("unauthorized handshake")
		}
	}
	keyID := newKey(t, h, "SOCKET", `"rpm":2`)
	key := os.Getenv("SOCKET")
	c := dialWS(t, s, key)
	if g.pool.Status().Seats[0].Active != 0 {
		t.Fatal("idle connection holds lease")
	}
	for _, bad := range []string{
		`{`, `{"type":"response.append"}`,
		`{"type":"response.create","model":"model"}`,
		`{"type":"response.create","model":"model","input":null}`,
		`{"type":"response.create","model":"model","input":"test","generate":false}`,
		`{"type":"response.create","model":"model","input":"test","previous_response_id":"resp_1"}`,
		`{"type":"response.create","model":"model","input":"test","stream":false}`,
		`{"type":"response.create","model":"model","input":"test","Store":true}`,
		`{"type":"response.create","model":"model","input":"test","conversation":"c"}`,
	} {
		wsWrite(t, c, bad)
		wsRead(t, c, `"status":400`)
	}
	for range 2 {
		wsWrite(t, c, createWS)
		wsRead(t, c, "response.created")
		var seen bool
		for i := 0; i < 16; i++ {
			frame := wsRead(t, c, `"type":"response.`)
			seen = seen || strings.Contains(frame, "response.output_text.delta")
			if strings.Contains(frame, "response.completed") {
				break
			}
			if i == 15 {
				t.Fatal("terminal missing")
			}
		}
		if !seen || g.pool.Status().Seats[0].Active != 0 {
			t.Fatal("delta missing or leaked lease")
		}
	}
	page := requestLog(t, h, "", key, "private-thread", "private-input", "private-output")
	if len(page.Items) != 2 || page.Summary.Completed != 2 || page.Summary.TotalTokens != 26 || !page.Items[0].Affinity || page.Items[1].Affinity {
		t.Fatal("incorrect trace", page)
	}
	wsWrite(t, c, createWS)
	wsRead(t, c, `"status":429`)
	if call(h, "DELETE", "/admin/api/keys/"+keyID, "ADMIN", "").Code != 204 {
		t.Fatal("revoke")
	}
	wsWrite(t, c, createWS)
	wsRead(t, c, `"status":401`)
	if len(requestLog(t, h, "").Items) != 3 {
		t.Fatal("revoked key used")
	}
}

func TestSocketRejectsForeignOriginAndBinary(t *testing.T) {
	tokens(t)
	g, err := Load(strings.NewReader(config))
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(g.Handler(nil))
	defer s.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	key := os.Getenv("KEY")
	header := http.Header{"Authorization": {"Bearer " + key}, "Origin": {"https://foreign.example"}}
	c, resp, err := websocket.Dial(ctx, s.URL+"/v1/responses", &websocket.DialOptions{HTTPHeader: header})
	if err == nil || c != nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatal("foreign origin not rejected")
	}
	c = dialWS(t, s, key)
	if err := c.Write(ctx, websocket.MessageBinary, []byte(createWS)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Read(ctx); websocket.CloseStatus(err) != websocket.StatusUnsupportedData {
		t.Fatalf("binary should close, got %v", err)
	}
	if len(requestLog(t, s.Config.Handler, "").Items) != 0 {
		t.Fatal("binary frame dispatched")
	}
}

type socketBlocker struct{ started, stopped chan struct{} }

func (r socketBlocker) Run(ctx context.Context, _ turn.Request, _ turn.Emit) error {
	close(r.started)
	defer close(r.stopped)
	<-ctx.Done()
	return ctx.Err()
}

func TestSocketDisconnectAndOverlap(t *testing.T) {
	tokens(t)
	runner := socketBlocker{make(chan struct{}), make(chan struct{})}
	up := httptest.NewServer(worker.Handler(worker.Identity{ID: "pod", Seat: "s", Model: "model"}, os.Getenv("SECRET"), runner))
	defer up.Close()
	g, err := Load(strings.NewReader(strings.Replace(config, "http://localhost:9000", up.URL, 1)))
	if err != nil {
		t.Fatal(err)
	}
	g.pool.Observe("pod", true)
	s := httptest.NewServer(g.Handler(nil))
	defer s.Close()
	c := dialWS(t, s, os.Getenv("KEY"))
	defer c.CloseNow()
	wsWrite(t, c, createWS)
	select {
	case <-runner.started:
	case <-time.After(3 * time.Second):
		t.Fatal("not dispatched")
	}
	wsWrite(t, c, createWS)
	wsRead(t, c, `"status":409`)
	_ = c.CloseNow()
	select {
	case <-runner.stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("no cancellation")
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		page := requestLog(t, s.Config.Handler, "")
		if g.pool.Status().Seats[0].Active == 0 && len(page.Items) == 1 && page.Summary.Cancelled == 1 {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("leaked lease or double dispatch")
}

func TestSocketDirectStream(t *testing.T) {
	tokens(t)
	t.Setenv("UPSTREAM", "vendor")
	var hits atomic.Int32
	release := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "response.create") || !strings.Contains(string(body), `"stream":true`) || r.Header.Get("Authorization") != "Bearer vendor" || r.Header.Get("Thread-Id") != "" {
			t.Error("bad upstream request")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, ": ignored\r\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"ok\"}\r\n\r\n")
		w.(http.Flusher).Flush()
		switch hits.Add(1) {
		case 1:
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			io.WriteString(w, "data: {\"type\":\"response.completed\",\n")
			w.(http.Flusher).Flush()
			io.WriteString(w, "data: \"response\":{\"status\":\"completed\"}}\n\ndata: [DONE]\n\n")
		case 2:
			io.WriteString(w, "data: {\"type\":\"response.failed\",\"response\":{\"status\":\"failed\"}}\n\n")
		case 3:
			panic(http.ErrAbortHandler)
		}
	}))
	defer up.Close()
	g, err := Load(strings.NewReader(fmt.Sprintf(apiOnly, up.URL)))
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(g.Handler(nil))
	defer s.Close()
	c := dialWS(t, s, os.Getenv("KEY"))
	defer c.CloseNow()
	wsWrite(t, c, createWS)
	wsRead(t, c, `"status":404`)
	for i, want := range []string{"response.completed", "response.failed", "stream_interrupted", "stream_interrupted"} {
		wsWrite(t, c, directWS)
		wsRead(t, c, "response.output_text.delta")
		if i == 0 {
			close(release)
		}
		wsRead(t, c, want)
	}
	if hits.Load() != 4 || g.pool.Status().Seats[0].Active != 0 {
		t.Fatal("replay or lease leak")
	}
}
