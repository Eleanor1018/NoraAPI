package gateway

import (
	"context"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

type stub struct{}

func (stub) Run(ctx context.Context, req turn.Request, emit turn.Emit) error {
	if err := emit(turn.Event{Delta: "hi"}); err != nil {
		return err
	}
	return emit(turn.Event{Call: &turn.Call{ID: "abc", Custom: true, Namespace: "functions", Name: "exec", Arguments: "text('ok')"}})
}
func TestConsoleAndGateway(t *testing.T) {
	tokens(t)
	runner := httptest.NewServer(worker.Handler(worker.Identity{ID: "pod", Seat: "s", Model: "model"}, os.Getenv("SECRET"), stub{}))
	defer runner.Close()
	g, err := Load(strings.NewReader(strings.Replace(config, "http://localhost:9000", runner.URL, 1)))
	if err != nil {
		t.Fatal(err)
	}
	g.pool.Observe("pod", true)
	h := g.Handler(fstest.MapFS{"index.html": {Data: []byte("console")}})
	request := func(method, path, key, body string, code int, contains string) {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if key != "" {
			r.Header.Set("Authorization", "Bearer "+os.Getenv(key))
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code != code || !strings.Contains(rec.Body.String(), contains) {
			t.Fatalf("%s %s: %d %.500s", method, path, rec.Code, rec.Body.String())
		}
	}
	request("GET", "/admin/", "", "", 200, "console")
	request("GET", "/admin/api/status", "KEY", "", 401, "")
	request("GET", "/admin/api/status", "SECRET", "", 401, "")
	request("GET", "/v1/models", "ADMIN", "", 401, "")
	request("GET", "/v1/models", "KEY", "", 200, "model")
	request("GET", "/v1/responses", "KEY", "", 426, "")
	const prompt = `{"input":"private","model":"model","stream":true}`
	request("POST", "/v1/responses", "KEY", prompt, 200, `"namespace":"functions"`)
	request("POST", "/v1/responses", "KEY", prompt, 200, "response.custom_tool_call_input.done")
	request("PUT", "/admin/api/workers/pod/drain", "KEY", `{"draining":true}`, 401, "")
	request("PUT", "/admin/api/workers/pod/drain", "ADMIN", `{"draining":true}`, 204, "")
	request("POST", "/v1/responses", "KEY", prompt, 503, "")
	request("GET", "/admin/api/status", "ADMIN", "", 200, `"draining":true`)
	request("PUT", "/admin/api/workers/pod/drain", "ADMIN", `{"draining":false}`, 204, "")
	request("POST", "/v1/responses", "KEY", prompt, 200, "response.completed")
}
