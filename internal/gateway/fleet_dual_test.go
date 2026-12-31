package gateway

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/observe"
	"github.com/Eleanor1018/NoraAPI/internal/scheduler"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// TestDeployedFleetDual spends up to four turns. Only the operator can
// confirm actual overlap, instance identity and cancellation in gateway logs.
func TestDeployedFleetDual(t *testing.T) {
	if os.Getenv("NORA_DUAL_TEST") != "1" {
		t.Skip("requires two dedicated single-model keys and a test gateway")
	}
	probe := dualProbe{
		origin: os.Getenv("NORA_TEST_ORIGIN"), model: os.Getenv("NORA_MODEL"),
		keys: [2]string{os.Getenv("NORA_CLIENT_KEY"), os.Getenv("NORA_SECOND_CLIENT_KEY")},
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	records, err := probe.run(ctx, &http.Transport{})
	for i, rec := range records {
		if rec.outcome != "" {
			t.Logf("client=%c phase=%s request_id=%s http=%d outcome=%s elapsed_ms=%d",
				'A'+i%2, [2]string{"cancel", "recovery"}[i/2], rec.id, rec.status, rec.outcome, rec.elapsed.Milliseconds())
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Log("Client checks passed. Verify dispatch counts, replica overlap and lease release by request ID in gateway logs.")
}

const dualLongPrompt = "List the numbers from 1 to 500 in order, one per line. Begin immediately and use no tools."

var (
	dualRequestID   = regexp.MustCompile(`^[A-Z2-7]{26}$`) // Gateway.begin uses rand.Text.
	dualBothVisible = errors.New("both streams produced visible text")
)

type dualProbe struct {
	origin, model string
	keys          [2]string
	thread        string
	markers       [2]string
}

type dualRecord struct {
	id, outcome string
	status      int
	elapsed     time.Duration
}

// The deployed client can only list its own models and create responses.
// Do not propagate proxy settings, redirects, raw transport errors or bodies.
func (p dualProbe) run(ctx context.Context, transport *http.Transport) ([4]dualRecord, error) {
	var records [4]dualRecord
	u, err := url.Parse(p.origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || p.origin != "https://"+u.Host ||
		!identifier.MatchString(p.model) || p.keys[0] == "" || p.keys[1] == "" || p.keys[0] == p.keys[1] ||
		strings.TrimSpace(p.keys[0]) != p.keys[0] || strings.TrimSpace(p.keys[1]) != p.keys[1] {
		return records, errors.New("expected a bare HTTPS gateway origin, a model and two distinct test keys")
	}
	tr := transport.Clone()
	tr.Proxy, tr.DisableKeepAlives = nil, true
	client := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	for _, key := range p.keys {
		if !p.singleModel(ctx, client, key) {
			return records, errors.New("both keys must grant only the specified test model")
		}
	}
	p.thread = "dual-" + rand.Text()
	p.markers = [2]string{rand.Text(), rand.Text()}
	ids := make(map[string]bool)
	for stage, want := range []string{"cancel_sent", "marker_matched"} {
		pair, stop := context.WithCancelCause(ctx)
		var ready atomic.Int32
		var wg sync.WaitGroup
		for i := range p.keys {
			wg.Go(func() {
				rec := &records[2*stage+i]
				marker := ""
				if stage == 1 {
					marker = p.markers[i]
				}
				started := time.Now()
				rec.outcome = p.stream(pair, client, p.keys[i], marker, rec, func() {
					if ready.Add(1) == 2 {
						stop(dualBothVisible)
					}
				})
				rec.elapsed = time.Since(started)
				if rec.outcome != want {
					stop(nil)
				}
			})
		}
		wg.Wait()
		stop(nil)
		for _, rec := range records[2*stage : 2*stage+2] {
			if rec.outcome != want || rec.id == "" || ids[rec.id] {
				return records, errors.New("dual stream check failed or request ID was not unique")
			}
			ids[rec.id] = true
		}
	}
	return records, nil
}

func (p dualProbe) singleModel(ctx context.Context, client *http.Client, key string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.origin+"/v1/models", nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+key)
	res, err := client.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	var list struct{ Data []struct{ ID string } }
	data, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	return res.StatusCode == http.StatusOK && err == nil && len(data) < 64<<10 &&
		json.Unmarshal(data, &list) == nil && len(list.Data) == 1 && list.Data[0].ID == p.model
}

func (p dualProbe) stream(ctx context.Context, client *http.Client, key, marker string, rec *dualRecord, first func()) string {
	prompt := dualLongPrompt
	if marker != "" {
		prompt = markerPrefix + marker
	}
	body, _ := json.Marshal(map[string]any{"model": p.model, "input": prompt, "stream": true})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.origin+"/v1/responses", bytes.NewReader(body))
	if err != nil {
		return "invalid_request"
	}
	req.GetBody = nil // no replay
	req.Header.Set("Thread-Id", p.thread)
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	res, err := client.Do(req)
	if err != nil {
		return "transport_failed"
	}
	defer res.Body.Close()
	rec.status = res.StatusCode
	id := res.Header.Get("X-Request-ID")
	if !dualRequestID.MatchString(id) || len(res.Header.Values("X-Request-ID")) != 1 {
		return "invalid_request_id"
	}
	for _, private := range []string{p.keys[0], p.keys[1], p.thread, p.markers[0], p.markers[1], p.model} {
		if strings.Contains(private, id) {
			return "invalid_request_id"
		}
	}
	rec.id = id
	if res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		return "unexpected_response"
	}
	return readDualStream(ctx, res.Body, marker, first)
}

func readDualStream(ctx context.Context, body io.Reader, marker string, first func()) string {
	var decoder observe.SSEDecoder
	var answer strings.Builder
	visible, complete := false, false
	invalid := errors.New("invalid stream")
	onEvent := func(data []byte) error {
		var event struct {
			Type, Delta string
			Item        struct{ Type string }
			Response    struct {
				Status string
				Output []struct {
					Type    string
					Content []struct{ Type, Text string }
				}
			}
		}
		if complete || json.Unmarshal(data, &event) != nil || event.Type == "" {
			return invalid
		}
		switch event.Type {
		case "response.output_text.delta":
			if marker == "" {
				if !visible && strings.TrimSpace(event.Delta) != "" {
					visible = true
					first()
				}
			} else {
				answer.WriteString(event.Delta)
				if answer.Len() > 256 {
					return invalid
				}
			}
		case "response.output_item.added", "response.output_item.done":
			if event.Item.Type != "message" {
				return invalid
			}
		case "response.completed":
			out := event.Response.Output
			if marker == "" || event.Response.Status != "completed" || strings.TrimSpace(answer.String()) != marker ||
				len(out) != 1 || out[0].Type != "message" || len(out[0].Content) != 1 || out[0].Content[0].Type != "output_text" || strings.TrimSpace(out[0].Content[0].Text) != marker {
				return invalid
			}
			complete = true
		case "error", "response.failed", "response.cancelled", "response.incomplete":
			return invalid
		}
		return nil
	}
	src := &io.LimitedReader{R: body, N: 2 << 20}
	buf := make([]byte, 8192)
	for {
		n, err := src.Read(buf)
		if src.N == 0 || decoder.Feed(buf[:n], onEvent) != nil {
			return "invalid_stream"
		}
		if visible && context.Cause(ctx) == dualBothVisible {
			return "cancel_sent"
		}
		if err == io.EOF && complete {
			return "marker_matched"
		}
		if err != nil {
			return "stream_interrupted"
		}
	}
}

func TestReverseFleetDual(t *testing.T) {
	var calls, cancelled atomic.Int32
	f := newFleet(t, func(id string) fleetRunner {
		return func(ctx context.Context, q turn.Request, emit turn.Emit) error {
			var msg struct{ Content []struct{ Text string } }
			if calls.Add(1) > 4 || q.Scope == "" || len(q.Input) != 1 || json.Unmarshal(q.Input[0], &msg) != nil || len(msg.Content) != 1 {
				return turn.ErrInvalid
			}
			text := msg.Content[0].Text
			if marker, ok := strings.CutPrefix(text, markerPrefix); ok {
				return emit(turn.Event{Delta: marker})
			}
			if text != dualLongPrompt {
				return turn.ErrInvalid
			}
			if err := emit(turn.Event{Delta: "private-" + id}); err != nil {
				return err
			}
			<-ctx.Done()
			cancelled.Add(1)
			return ctx.Err()
		}
	})
	var mu sync.Mutex
	var thread string
	edge := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/responses" {
			mu.Lock()
			if thread == "" {
				thread = r.Header.Get("Thread-Id")
			}
			if thread == "" || thread != r.Header.Get("Thread-Id") {
				t.Error("expected the same thread for all four turns")
			}
			mu.Unlock()
		}
		f.server.Config.Handler.ServeHTTP(w, r)
	}))
	defer edge.Close()
	p := dualProbe{origin: edge.URL, model: "gpt-5.4", keys: [2]string{os.Getenv("LAPTOP"), os.Getenv("DESKTOP")}}
	records, err := p.run(f.ctx, edge.Client().Transport.(*http.Transport))
	if err != nil {
		t.Fatalf("%v: %+v", err, records)
	}
	f.wait(t, func(s scheduler.Status) bool {
		return cancelled.Load() == 2 && s.Seats[0].Active == 0 && requestLog(t, f.server.Config.Handler, "").Total >= 4
	})
	f.checkIdle(t)
	mu.Lock()
	defer mu.Unlock()
	page := requestLog(t, f.server.Config.Handler, "", p.keys[0], p.keys[1], "private-", dualLongPrompt, thread)
	if calls.Load() != 4 || page.Total != 4 || page.Summary.Cancelled != 2 || page.Summary.Completed != 2 {
		t.Fatal("missing cancellation, recovery or unexpected replay")
	}
	byID := make(map[string]telemetry.Record)
	for _, r := range page.Items {
		byID[r.ID] = r
	}
	var first [2]string
	keyIDs := [2]string{f.keys["LAPTOP"], f.keys["DESKTOP"]}
	for i, rec := range records {
		r, ok := byID[rec.id]
		if !ok || r.KeyID != keyIDs[i%2] || r.Backend == "" {
			t.Fatal("wrong project or missing dispatch")
		}
		if i < 2 {
			first[i] = r.Backend
			if r.Outcome != telemetry.Cancelled || r.Reason != "client_disconnected" {
				t.Fatal("missing disconnect")
			}
		} else if r.Outcome != telemetry.Completed || !r.Affinity || r.Backend != first[i%2] {
			t.Fatal("lost affinity after cancellation")
		}
	}
	if first[0] == "" || first[1] == "" || first[0] == first[1] {
		t.Fatal("expected two independently occupied replicas")
	}
}

func TestReverseFleetDualGuards(t *testing.T) {
	// Even an ID-shaped secret echoed by an upstream must not reach the
	// operator's diagnostic record. A rejected preflight cannot spend a turn.
	for _, mode := range []string{"path", "duplicate_key", "redirect", "extra_model", "reflected_id", "upstream_error"} {
		t.Run(mode, func(t *testing.T) {
			var lists, turns atomic.Int32
			keys := [2]string{rand.Text(), rand.Text()}
			const bodySecret = "private-error-body"
			edge := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/models":
					n := lists.Add(1)
					if mode == "redirect" {
						http.Redirect(w, r, "/unexpected", http.StatusTemporaryRedirect)
						return
					}
					if mode == "extra_model" && n == 2 {
						io.WriteString(w, `{"data":[{"id":"m"},{"id":"other"}]}`)
						return
					}
					io.WriteString(w, `{"data":[{"id":"m"}]}`)
				case "/v1/responses":
					turns.Add(1)
					id := rand.Text()
					if mode == "reflected_id" {
						id = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
					}
					w.Header().Set("X-Request-ID", id)
					http.Error(w, bodySecret, http.StatusBadGateway)
				default:
					t.Error("followed redirect or contacted non-client endpoint")
				}
			}))
			defer edge.Close()
			p := dualProbe{origin: edge.URL, model: "m", keys: keys}
			if mode == "path" {
				p.origin += "/unexpected"
			}
			if mode == "duplicate_key" {
				p.keys[1] = p.keys[0]
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			records, err := p.run(ctx, edge.Client().Transport.(*http.Transport))
			if err == nil {
				t.Fatal("accepted unsafe or failed probe")
			}
			report := fmt.Sprint(records, err)
			for _, secret := range []string{keys[0], keys[1], bodySecret, edge.URL} {
				if strings.Contains(report, secret) {
					t.Fatal("diagnostics exposed private data")
				}
			}
			switch mode {
			case "path", "duplicate_key":
				if lists.Load() != 0 || turns.Load() != 0 {
					t.Fatal("contacted origin with invalid configuration")
				}
			case "redirect", "extra_model":
				if turns.Load() != 0 {
					t.Fatal("generated before both grants were confirmed")
				}
			default:
				if lists.Load() != 2 || turns.Load() < 1 || turns.Load() > 2 {
					t.Fatal("missing attempt, recovery after failure or unexpected replay")
				}
			}
		})
	}
}

func TestReverseFleetDualStream(t *testing.T) {
	const delta = "data: " + `{"type":"response.output_text.delta","delta":"abc"}` + "\n\n"
	const done = "data: " + `{"type":"response.completed","response":{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"abc"}]}]}}` + "\n\n"
	const fail = "data: " + `{"type":"response.failed"}` + "\n\n"
	const tool = "data: " + `{"type":"response.output_item.added","item":{"type":"function_call"}}` + "\n\n"
	for _, body := range []string{delta, done, delta + fail, delta + done + fail, tool + delta + done, delta + strings.Replace(done, "abc", "xyz", 1)} {
		if readDualStream(t.Context(), strings.NewReader(body), "abc", nil) == "marker_matched" {
			t.Error("accepted missing, mismatched or failed recovery")
		}
	}
	first := 0
	const blank = ": keepalive\n\ndata: " + `{"type":"response.output_text.delta","delta":" "}` + "\n\n"
	if got := readDualStream(t.Context(), strings.NewReader(blank+delta+delta+done), "", func() { first++ }); got == "cancel_sent" || first != 1 {
		t.Fatal("a single completed stream cannot confirm both clients reached visible text")
	}
}
