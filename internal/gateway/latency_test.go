package gateway

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/backend"
	"github.com/Eleanor1018/NoraAPI/internal/scheduler"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
)

func TestSubscriptionLatencyTieBreak(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tokens(t)
		g, err := Load(strings.NewReader(bootstrap))
		if err != nil {
			t.Fatal(err)
		}
		h := g.Handler(nil)
		if call(h, "POST", "/admin/api/seats", "ADMIN", `{"id":"s","capacity":2}`).Code != 201 {
			t.Fatal("seat")
		}
		route := backend.Route{Kind: scheduler.Runner, Provider: "codex", Protocol: backend.Responses, UpstreamModel: "m", AuthMode: account.Subscription}
		for i, id := range []string{"slow", "fast"} {
			endpoint := backend.Endpoint{Execute: func(w http.ResponseWriter, _ *http.Request, _ []byte, rec *telemetry.Record) error {
				time.Sleep(time.Second >> i)
				rec.MarkContent()
				rec.Outcome = telemetry.Completed
				return json.NewEncoder(w).Encode(id)
			}}
			if err := g.backends.Register(id, "s", "m", route, endpoint); err != nil {
				t.Fatal(err)
			}
			g.pool.Extend(nil, []scheduler.Worker{{ID: id, Seat: "s", Model: "m"}})
			g.pool.Observe(id, true)
		}
		newKey(t, h, "CLIENT", `"models":["m"]`)
		send := func(effort, want string) {
			t.Helper()
			out := call(h, "POST", "/v1/responses", "CLIENT", `{"model":"m","input":"private","reasoning":{"effort":"`+effort+`"}}`)
			if out.Code != 200 || strings.TrimSpace(out.Body.String()) != `"`+want+`"` {
				t.Fatal(out.Code, out.Body.String(), want)
			}
		}
		for range 3 {
			send("high", "slow")
			send("high", "fast")
		}
		send("high", "fast")
		send("low", "slow")
		rows := requestLog(t, h, "", "private").Items
		if len(rows) != 8 || rows[1].Selection != "latency" || rows[0].Selection != "load" {
			t.Fatal(rows)
		}
	})
}
