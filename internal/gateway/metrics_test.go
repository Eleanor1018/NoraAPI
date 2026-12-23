package gateway

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
)

func readMetrics(t *testing.T, h http.Handler, suffix string, secrets ...string) telemetry.Metrics {
	t.Helper()
	res := call(h, "GET", "/admin/api/metrics"+suffix, "ADMIN", "")
	if res.Code != 200 || res.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("metrics: HTTP %d, expected non-cacheable 200", res.Code)
	}
	for _, secret := range append(secrets, `"items"`, `"key_id"`, `"seat"`, `"backend"`, os.Getenv("ADMIN")) {
		if strings.Contains(res.Body.String(), secret) {
			t.Fatal("metrics leaked request metadata")
		}
	}
	var report struct {
		telemetry.Metrics
		Dropped *uint64 `json:"dropped"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Dropped == nil || *report.Dropped != 0 || report.Capacity != telemetry.DefaultHistoryCapacity {
		t.Fatal("missing persistence or history status")
	}
	return report.Metrics
}

func TestMetricsAccessAndWindows(t *testing.T) {
	tokens(t)
	g, err := Load(strings.NewReader(config))
	if err != nil {
		t.Fatal(err)
	}
	h := g.Handler(nil)
	for _, cred := range []string{"", "KEY", "SECRET"} {
		if res := call(h, "GET", "/admin/api/metrics", cred, ""); res.Code != 401 {
			t.Fatalf("unexpected HTTP %d", res.Code)
		}
	}
	for _, params := range []string{"window=", "window=1d", "window=%zz", "window=1h&window=24h", "seat=a", "window=1h&limit=1"} {
		if res := call(h, "GET", "/admin/api/metrics?"+params, "ADMIN", ""); res.Code != 400 {
			t.Fatalf("accepted invalid filter %q", params)
		}
	}
	for suffix, span := range map[string]time.Duration{"": time.Hour, "?window=15m": 15 * time.Minute, "?window=1h": time.Hour, "?window=24h": 24 * time.Hour} {
		m := readMetrics(t, h, suffix)
		if m.Until.Sub(m.Since) != span || m.Summary.Requests != 0 || m.Limited {
			t.Errorf("bad empty window %q", suffix)
		}
	}
}

// Coarse wall clocks can timestamp a fast rejection and a dashboard refresh
// at exactly the same instant. Freeze the clock to exercise that boundary.
func TestMetricsSameClockTick(t *testing.T) {
	tokens(t)
	g, err := Load(strings.NewReader(config))
	if err != nil {
		t.Fatal(err)
	}
	h := g.Handler(nil)
	synctest.Test(t, func(t *testing.T) {
		now := time.Now().UTC()
		res := call(h, "POST", "/v1/responses", "KEY", `{"model":"missing","input":"x"}`)
		if res.Code != 404 {
			t.Fatal("expected rejection")
		}
		m := readMetrics(t, h, "")
		if m.Summary.Rejected != 1 || m.LastMinute.Rejected != 1 || m.Buckets[len(m.Buckets)-1].Rejected != 1 {
			t.Fatalf("same-tick rejection missing: now=%s until=%s count=%d", now, m.Until, m.Summary.Rejected)
		}
	})
}
