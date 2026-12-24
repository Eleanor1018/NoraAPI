package gateway

import (
	"net/http"
	"net/url"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
)

// Fixed spans bound both the query cost and the size of the response.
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

func (g *Gateway) metrics(w http.ResponseWriter, r *http.Request) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	window := time.Hour
	if len(q) > 0 {
		window = metricWindows[q.Get("window")]
	}
	if err != nil || window == 0 || len(q) > 1 || len(q["window"]) > 1 {
		reject(w, http.StatusBadRequest)
		return
	}
	respond(w, http.StatusOK, struct {
		telemetry.Metrics
		Dropped uint64 `json:"dropped"`
	}{g.history.Metrics(liveUntil(), window), g.db.DroppedRequests()})
}
