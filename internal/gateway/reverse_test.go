package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/tunnel"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

const reverseConfig = `{"admin_env":"ADMIN","wait_seconds":2,"queue_limit":3,
 "seats":[{"id":"s","capacity":1,"key_env":"KEY"}],
 "backends":[{"id":"home","seat":"s","model":"model","kind":"runner","provider":"codex","protocol":"responses","connection":"reverse","secret_env":"SECRET"}]}`

func TestReverseRegistration(t *testing.T) {
	tokens(t)
	g, err := Load(strings.NewReader(reverseConfig))
	if err != nil {
		t.Fatal(err)
	}
	h := g.Handler(nil)
	for _, tc := range []struct{ id, key string }{{"home", "KEY"}, {"home", "ADMIN"}, {"other", "SECRET"}} {
		r := httptest.NewRequest("GET", "/internal/runners/"+tc.id+"/connect", nil)
		r.Header.Set("Authorization", "Bearer "+os.Getenv(tc.key))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 401 {
			t.Fatal("incorrect runner identity accepted")
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	server := httptest.NewServer(h)
	defer server.Close()
	check := func(healthy bool) {
		t.Helper()
		for g.pool.Status().Workers[0].Healthy != healthy {
			if ctx.Err() != nil {
				t.Fatal("health transition timed out")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	id := worker.Identity{ID: "home", Model: "model", Seat: "s"}
	key := os.Getenv("SECRET")
	run, stop := context.WithCancel(ctx)
	defer stop()
	go tunnel.Connect(run, server.URL, id.ID, key, worker.Handler(id, key, stub{}))
	check(true)
	r, _ := http.NewRequestWithContext(ctx, "POST", server.URL+"/v1/responses", strings.NewReader(`{"model":"model","input":"hi","stream":true}`))
	r.Header.Set("Authorization", "Bearer "+os.Getenv("KEY"))
	res, err := server.Client().Do(r)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(data), "response.completed") {
		t.Fatalf("%s: %.500s", res.Status, data)
	}
	stop()
	check(false)
}
