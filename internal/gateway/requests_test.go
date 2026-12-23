package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

func TestRequestLogAfterRestart(t *testing.T) {
	tokens(t)
	path := filepath.Join(t.TempDir(), "state.db")
	g, h := loadDB(t, path)
	if call(h, "POST", "/admin/api/seats", "ADMIN", `{"id":"a","capacity":1}`).Code != 201 {
		t.Fatal("seat")
	}
	var k struct{ Key, ID string }
	out := call(h, "POST", "/admin/api/keys", "ADMIN", `{"seat":"a","name":"client"}`)
	if json.Unmarshal(out.Body.Bytes(), &k) != nil || k.Key == "" {
		t.Fatal("key")
	}
	t.Setenv("CLIENT", k.Key)
	for i := range 2 {
		resp := call(h, "POST", "/v1/responses", "CLIENT", `{"model":"secret-unregistered-model","input":"private-input"}`)
		id := resp.Header().Get("X-Request-ID")
		if id == "" || resp.Code != 404 {
			t.Fatal("expected rejection", resp.Code)
		}
		if i == 0 {
			if err := g.db.Close(); err != nil {
				t.Fatal(err)
			}
			_, h = loadDB(t, path)
		}
		report := readMetrics(t, h, "", "secret-unregistered-model", "private-input", k.ID, k.Key)
		if report.Summary.Rejected != i+1 || report.Dispatched != 0 || report.Queue.Samples != 0 {
			t.Fatal("rejected requests lost after restart or counted as dispatched")
		}
		p := requestLog(t, h, "?request_id="+id, "secret-unregistered-model", "private-input", k.Key)
		if len(p.Items) != 1 || p.Items[0].KeyID != k.ID || p.Summary.Rejected != 1 || p.Items[0].Backend != "" {
			t.Fatal("lost rejection or key ID", i)
		}
	}
	for _, q := range []string{"since=bad", "until=bad", "offset=-1", "limit=0", "since=2026-01-02T00:00:00Z&until=2026-01-01T00:00:00Z"} {
		if call(h, "GET", "/admin/api/requests?"+q, "ADMIN", "").Code != 400 {
			t.Error("bad filter accepted", q)
		}
	}
}

type usageRunner struct{}

func (usageRunner) Run(_ context.Context, _ turn.Request, emit turn.Emit) error {
	one, in, out, total := int64(1), int64(10), int64(3), int64(13)
	for _, e := range []turn.Event{
		{KeepAlive: true},
		{Usage: &telemetry.Usage{Output: &one}},
		{Delta: "private-output"},
		{Usage: &telemetry.Usage{Input: &in, Output: &out, Total: &total}},
	} {
		if err := emit(e); err != nil {
			return err
		}
	}
	return nil
}

func TestRunnerLogDoesNotAlterPublicEvents(t *testing.T) {
	tokens(t)
	runner := httptest.NewServer(worker.Handler(worker.Identity{ID: "pod", Seat: "s", Model: "model"}, os.Getenv("SECRET"), usageRunner{}))
	defer runner.Close()
	g, err := Load(strings.NewReader(strings.Replace(config, "http://localhost:9000", runner.URL, 1)))
	if err != nil {
		t.Fatal(err)
	}
	g.pool.Observe("pod", true)
	h := g.Handler(nil)
	out := call(h, "POST", "/v1/responses", "KEY", `{"model":"model","input":"private-input","stream":true}`)
	if out.Code != 200 || !strings.Contains(out.Body.String(), "response.completed") || strings.Contains(out.Body.String(), `"total_tokens":13`) {
		t.Fatal("wire events changed")
	}
	p := requestLog(t, h, "", "private-", os.Getenv("KEY"))
	if len(p.Items) != 1 || p.Summary.Completed != 1 || p.Summary.TotalTokens != 13 || p.Summary.OutputTokens != 3 || p.Items[0].FirstMS == nil {
		t.Fatalf("snapshot %+v", p.Summary)
	}
}

func TestClientCancellationAfterFirstDelta(t *testing.T) {
	const fragment = "data: {\"type\":\"response.output_text.delta\",\"delta\":\"first\"}\n\n"
	rec := disconnectAfterEvent(t, fragment, telemetry.Cancelled)
	if rec.FirstMS == nil || rec.Reason != "client_disconnected" {
		t.Fatal("expected first delta then disconnect", rec)
	}
}

func TestTerminalSurvivesLateDisconnect(t *testing.T) {
	for _, outcome := range []string{telemetry.Completed, telemetry.Failed, telemetry.Incomplete, telemetry.Cancelled} {
		t.Run(outcome, func(t *testing.T) {
			event := fmt.Sprintf("data: {\"type\":\"response.%s\",\"response\":{\"status\":%q,\"usage\":{\"total_tokens\":7}}}\n\n", outcome, outcome)
			rec := disconnectAfterEvent(t, event, outcome)
			if rec.Usage.Total == nil || *rec.Usage.Total != 7 {
				t.Fatal("lost final usage", rec)
			}
		})
	}
}

func disconnectAfterEvent(t *testing.T, event, outcome string) telemetry.Record {
	t.Helper()
	tokens(t)
	t.Setenv("UPSTREAM", "fake-vendor")
	done := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, event)
		w.(http.Flusher).Flush()
		// Hold EOF until the client has received the terminal.
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
			t.Error("upstream still running")
		}
	}))
	defer up.Close()
	g, err := Load(strings.NewReader(fmt.Sprintf(apiOnly, up.URL)))
	if err != nil {
		t.Fatal(err)
	}
	h := g.Handler(nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		h.ServeHTTP(w, r)
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", srv.URL+"/v1/responses", strings.NewReader(`{"model":"paid","input":"test","stream":true}`))
	req.Header.Set("Authorization", "Bearer "+os.Getenv("KEY"))
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, len(event))
	if _, err := io.ReadFull(res.Body, buf); err != nil || string(buf) != event {
		t.Fatal("event not delivered", err)
	}
	cancel()
	res.Body.Close()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("gateway did not release")
	}
	p := requestLog(t, h, "?request_id="+res.Header.Get("X-Request-ID"))
	if len(p.Items) != 1 || p.Items[0].Outcome != outcome || p.Items[0].Transport != "cancelled" {
		t.Fatalf("disconnect trace %+v", p.Items)
	}
	s := g.pool.Status()
	if (s.Completed == 1) != (outcome == telemetry.Completed) || s.Completed+s.Failed != 1 || s.Seats[0].Active != 0 {
		t.Fatal("wrong terminal accounting", s)
	}
	return p.Items[0]
}
