package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"testing/synctest"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
)

func TestRevokedKeyReportsOutstandingLeases(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		finish := make(chan struct{})
		hits := 0
		g := policyGateway(t, func(w http.ResponseWriter, r *http.Request, _ []byte, rec *telemetry.Record) error {
			hits++
			if hits > 2 {
				t.Error("extra request reached backend")
				return nil
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {}\n\n")
			if rec.Model == "a" {
				select {
				case <-finish:
					fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n")
					return nil
				case <-r.Context().Done():
				}
			} else {
				<-r.Context().Done()
			}
			return r.Context().Err()
		})
		h := g.Handler(nil)
		id := newKey(t, h, "CLIENT", `"max_concurrency":3`)
		start := func(model string) chan int {
			done := make(chan int, 1)
			go func() { done <- policyRequest(ctx, h, "CLIENT", model, "same") }()
			synctest.Wait()
			return done
		}
		check := func(active int, revoked bool) {
			t.Helper()
			var status struct {
				Keys []struct {
					ID      string
					Active  int
					Revoked bool
				}
			}
			out := call(h, "GET", "/admin/api/status", "ADMIN", "")
			if out.Code != 200 || json.Unmarshal(out.Body.Bytes(), &status) != nil || len(status.Keys) != 1 {
				t.Fatal("missing key status")
			}
			if k := status.Keys[0]; k.ID != id || k.Active != active || k.Revoked != revoked {
				t.Fatalf("key status = %+v, want active %d, revoked %v", k, active, revoked)
			}
		}
		first, queued, other := start("a"), start("a"), start("b")
		check(3, false)
		if g.pool.Status().Queued != 1 || hits != 2 {
			t.Fatal("expected two streams and one queued request")
		}
		path := "/admin/api/keys/" + id
		if call(h, "PUT", path, "ADMIN", `{"rpm":10}`).Code != 204 || call(h, "DELETE", path, "ADMIN", "").Code != 204 {
			t.Fatal("edit or revoke failed")
		}
		check(3, true)
		if policyRequest(ctx, h, "CLIENT", "a", "new") != 401 {
			t.Fatal("revoked key admitted a new request")
		}
		close(finish)
		if <-first != 200 || <-queued != 401 || hits != 2 {
			t.Fatal("revocation interrupted a stream or dispatched a queued request")
		}
		check(1, true)
		cancel()
		<-other
		check(0, true)
		if len(g.revokedLeases) != 0 || len(g.keys) != 0 {
			t.Fatal("revoked key or its counter survived the last release")
		}
	})
}
