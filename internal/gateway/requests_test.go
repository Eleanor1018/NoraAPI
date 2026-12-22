package gateway

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
