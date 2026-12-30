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
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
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

type usageRunner struct{ empty bool }

func (u usageRunner) Run(ctx context.Context, _ turn.Request, emit turn.Emit) error {
	if u.empty {
		turn.Path(ctx).EmptyCause = "empty_message"
	}
	one, in, out, total := int64(1), int64(10), int64(3), int64(13)
	for _, e := range []turn.Event{
		{KeepAlive: true},
		{Usage: &telemetry.Usage{Output: &one}},
		{Delta: "private-output"},
		{Usage: &telemetry.Usage{Input: &in, Output: &out, Total: &total}},
	} {
		if u.empty && e.Delta != "" {
			continue
		}
		if err := emit(e); err != nil {
			return err
		}
	}
	return nil
}

func TestRunnerCompletionRequiresContent(t *testing.T) {
	t.Run("text", func(t *testing.T) { testRunnerLog(t, usageRunner{}) })
	t.Run("usage only", func(t *testing.T) { testRunnerLog(t, usageRunner{empty: true}) })
}

func testRunnerLog(t *testing.T, source usageRunner) {
	tokens(t)
	runner := httptest.NewServer(worker.Handler(worker.Identity{ID: "pod", Seat: "s", Model: "model"}, os.Getenv("SECRET"), source))
	defer runner.Close()
	g, err := Load(strings.NewReader(strings.Replace(config, "http://localhost:9000", runner.URL, 1)))
	if err != nil {
		t.Fatal(err)
	}
	g.pool.Observe("pod", true)
	h := g.Handler(nil)
	out := call(h, "POST", "/v1/responses", "KEY", `{"model":"model","input":"private-input","stream":true}`)
	data := out.Body.String()
	if out.Code != 200 || strings.Contains(data, `"total_tokens":13`) || strings.Contains(data, "empty_output") || strings.Contains(data, "empty_message") {
		t.Fatal("unexpected status or public diagnostic")
	}
	p := requestLog(t, h, "", "private-", os.Getenv("KEY"))
	if len(p.Items) != 1 || p.Summary.TotalTokens != 13 || p.Summary.OutputTokens != 3 || (p.Items[0].FirstMS == nil) != source.empty {
		t.Fatalf("snapshot %+v", p.Summary)
	}
	rec := p.Items[0]
	if !source.empty {
		if !strings.Contains(data, "response.completed") || p.Summary.Completed != 1 || rec.Reason != "" || rec.EmptyCause != "" {
			t.Fatal("expected successful response")
		}
		return
	}
	if !strings.Contains(data, "response.incomplete") || strings.Contains(data, "response.completed") || rec.Transport != "complete" ||
		rec.Outcome != telemetry.Incomplete || rec.Reason != "empty_output" || rec.EmptyCause != "empty_message" {
		t.Fatalf("empty terminal misclassified: %+v", rec)
	}
	m := readMetrics(t, h, "")
	if m.Summary.Completed != 0 || m.Summary.Incomplete != 1 || m.First.Samples != 0 || m.Summary.TPSSamples != 0 ||
		len(m.Reasons) != 1 || m.Reasons[0].Reason != "empty_output" {
		t.Fatal("empty response distorted failure, first-content or output rate metrics")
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

func TestRequestWindow(t *testing.T) {
	tokens(t)
	g, err := Load(strings.NewReader(config))
	if err != nil {
		t.Fatal(err)
	}
	h := g.Handler(nil)
	for _, q := range []string{"window=", "window=30m", "window=1h&window=1h", "window=7d&since=", "window=15m&until=2026-01-01T00:00:00Z", "window=1h&limit=0"} {
		if got := call(h, "GET", "/admin/api/requests?"+q, "ADMIN", "").Code; got != 400 {
			t.Errorf("%s: got %d, want 400", q, got)
		}
	}
	if call(h, "GET", "/admin/api/metrics?window=7d", "ADMIN", "").Code != 400 {
		t.Fatal("metrics accepted log-only range")
	}
	synctest.Test(t, func(t *testing.T) {
		start := time.Now().UTC()
		res := call(h, "POST", "/v1/responses", "KEY", `{"model":"missing","input":"x"}`)
		if res.Code != 404 {
			t.Fatalf("expected rejection, got %d", res.Code)
		}
		id := res.Header().Get("X-Request-ID")
		check := func(window string, want int) {
			t.Helper()
			q := "?window=" + window
			p := requestLog(t, h, q+"&limit=1&request_id="+id)
			if p.Total != want || len(p.Items) != want {
				t.Fatalf("window %s after %s: got %d, want %d", window, time.Since(start), p.Total, want)
			}
			if window != "7d" {
				m := readMetrics(t, h, q)
				if !reflect.DeepEqual(p.Summary, m.Summary) || !reflect.DeepEqual(p.ByModel, m.ByModel) {
					t.Fatalf("log and dashboard diverged for %s", window)
				}
			}
		}
		check("15m", 1)
		for _, tc := range []struct {
			name string
			span time.Duration
		}{
			{"15m", 15 * time.Minute}, {"1h", time.Hour}, {"24h", 24 * time.Hour}, {"7d", 7 * 24 * time.Hour},
		} {
			time.Sleep(time.Until(start.Add(tc.span)) - time.Nanosecond)
			check(tc.name, 1)
			time.Sleep(time.Nanosecond)
			check(tc.name, 0)
		}
		if requestLog(t, h, "").Total != 1 || requestLog(t, h, "?since="+start.Format(time.RFC3339Nano)).Total != 1 {
			t.Fatal("relative expiry affected absolute or unfiltered queries")
		}
	})
}

// The Runner finished and reported usage, but the downstream client left
// during the final write. Operators must be able to see both facts.
func TestRunnerEndBeforeDeliveryFailure(t *testing.T) {
	tokens(t)
	runner := httptest.NewServer(worker.Handler(worker.Identity{ID: "pod", Seat: "s", Model: "model"}, os.Getenv("SECRET"), usageRunner{}))
	defer runner.Close()
	g, err := Load(strings.NewReader(strings.Replace(config, "http://localhost:9000", runner.URL, 1)))
	if err != nil {
		t.Fatal(err)
	}
	g.pool.Observe("pod", true)
	h := g.Handler(nil)
	r := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"model","input":"private-input","stream":true}`))
	r.Header.Set("Authorization", "Bearer "+os.Getenv("KEY"))
	out := &failCompletionWriter{ResponseRecorder: httptest.NewRecorder()}
	h.ServeHTTP(out, r)
	p := requestLog(t, h, "", "private-", os.Getenv("KEY"))
	if !out.failed || len(p.Items) != 1 || p.Items[0].Transport != "cancelled" || p.Items[0].Outcome != telemetry.Completed || p.Summary.TotalTokens != 13 {
		t.Fatalf("lost transport or model result: %+v", p.Items)
	}
}

type failCompletionWriter struct {
	*httptest.ResponseRecorder
	failed bool
}

func (w *failCompletionWriter) Write(data []byte) (int, error) {
	if strings.Contains(string(data), "response.completed") {
		w.failed = true
		return 0, io.ErrClosedPipe
	}
	return w.ResponseRecorder.Write(data)
}
