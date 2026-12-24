package gateway

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"reflect"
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

func TestCustomMetricsRange(t *testing.T) {
	tokens(t)
	g, err := Load(strings.NewReader(config))
	if err != nil {
		t.Fatal(err)
	}
	h := g.Handler(nil)
	start := time.Date(2026, 12, 20, 23, 43, 0, 0, time.FixedZone("UTC+8", 8*60*60))
	end := start.Add(4*24*time.Hour + 17*time.Minute + 5*time.Second)
	for _, ts := range []time.Time{start.Add(-1), start, end.Add(-time.Minute), end.Add(-1), end} {
		g.history.Add(telemetry.Record{StartedAt: ts, Model: "test", Outcome: telemetry.Completed})
	}
	query := "?" + url.Values{"since": {start.Format(time.RFC3339Nano)}, "until": {end.UTC().Format(time.RFC3339Nano)}}.Encode()
	m := readMetrics(t, h, query)
	if !m.Since.Equal(start) || !m.Until.Equal(end) || m.Since.Location() != time.UTC || len(m.Buckets) != 30 {
		t.Fatalf("unexpected range %v %v (%d buckets)", m.Since, m.Until, len(m.Buckets))
	}
	if m.Summary.Completed != 3 || m.LastMinute.Completed != 2 || m.Buckets[0].Completed != 1 || m.Buckets[29].Completed != 2 {
		t.Fatalf("incorrect bounds: %d completed, %d in last minute", m.Summary.Completed, m.LastMinute.Completed)
	}
	rows := requestLog(t, h, query)
	if !reflect.DeepEqual(m.Summary, rows.Summary) || !reflect.DeepEqual(m.ByModel, rows.ByModel) {
		t.Fatal("dashboard and request filters diverged")
	}
	day := readMetrics(t, h, "?since=2026-12-21T00:00:00Z&until=2026-12-22T00:00:00Z")
	if len(day.Buckets) != 24 {
		t.Fatalf("expected hourly buckets, got %d", len(day.Buckets))
	}
}

func TestInvalidCustomMetricsRange(t *testing.T) {
	tokens(t)
	g, err := Load(strings.NewReader(config))
	if err != nil {
		t.Fatal(err)
	}
	h := g.Handler(nil)
	const start = "since=2026-12-20T00:00:00Z"
	const end = "until=2026-12-21T00:00:00Z"
	const custom = start + "&" + end
	for _, query := range []string{
		start, end, "since=&" + end, start + "&until=", start + "&until=not-a-date",
		custom + "&window=1h", "window=15m&" + start, custom + "&limit=1", custom + "&" + start, custom + "&" + end,
		start + "&until=2026-12-20T00:00:00Z", start + "&until=2026-12-19T13:00:00Z",
		start + "&until=2026-12-20T00:00:00.000000029Z", start + "&until=2026-12-21T00:00:00.1234567891Z",
		start + "&until=2026-12-23T00:00:00%2B24:00", start + "&until=2026-12-23T10:00:00-00:60",
		start + "&until=2026-12-21T1:30:00Z", start + "&until=2026-12-32T12:00:00Z", start + "&until=2400-01-01T00:00:00Z",
		"since=9999-12-31T23:00:00Z&until=9999-12-31T23:59:00-01:00",
	} {
		if got := call(h, "GET", "/admin/api/metrics?"+query, "ADMIN", "").Code; got != 400 {
			t.Errorf("query %q returned HTTP %d, want 400", query, got)
		}
	}
}
