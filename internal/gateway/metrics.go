package gateway

import (
	"net/http"
	"net/url"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
)

// Named live windows are shared by the dashboard and request log.
var metricWindows = map[string]time.Duration{
	"15m": 15 * time.Minute,
	"1h":  time.Hour,
	"24h": 24 * time.Hour,
}

// The history uses [since, until). Include already finished requests whose
// start shares this clock tick, even on platforms with coarse wall clocks.
func liveUntil() time.Time {
	return time.Now().UTC().Add(time.Nanosecond)
}

func metricRange(q url.Values) (time.Time, time.Duration, bool) {
	switch {
	case len(q) == 0:
		return liveUntil(), time.Hour, true
	case len(q) == 1 && len(q["window"]) == 1:
		span := metricWindows[q.Get("window")]
		return liveUntil(), span, span != 0
	case len(q) == 2 && q.Has("since") && q.Has("until"):
		since, validStart := timeBound(q["since"])
		until, validEnd := timeBound(q["until"])
		span := until.Sub(since)
		// time.Time.Sub saturates for ranges larger than a time.Duration.
		return until, span, validStart && validEnd && span >= telemetry.MinMetricsWindow && since.Add(span).Equal(until)
	default:
		return time.Time{}, 0, false
	}
}

func (g *Gateway) metrics(w http.ResponseWriter, r *http.Request) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	until, window, ok := metricRange(q)
	if err != nil || !ok {
		reject(w, http.StatusBadRequest)
		return
	}
	respond(w, http.StatusOK, struct {
		telemetry.Metrics
		Dropped uint64 `json:"dropped"`
	}{g.history.Metrics(until, window), g.db.DroppedRequests()})
}
