package gateway

import (
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
)

// time.Parse also accepts single-digit hours, comma fractions, overflowing
// zone offsets and sub-nanosecond digits. Only accept exact RFC3339 bounds.
var timestampShape = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d{1,9})?(Z|[+-]([01]\d|2[0-3]):[0-5]\d)$`)

func timeBound(values []string) (time.Time, bool) {
	if len(values) != 1 || !timestampShape.MatchString(values[0]) {
		return time.Time{}, false
	}
	value, err := time.Parse(time.RFC3339Nano, values[0])
	value = value.UTC()
	// A zone offset can push an otherwise valid date outside JSON's year range.
	return value, err == nil && value.Year() >= 0 && value.Year() <= 9999
}

func requestFilter(q url.Values) (telemetry.Filter, bool) {
	f := telemetry.Filter{Seat: q.Get("seat"), Model: q.Get("model"), Backend: q.Get("backend"), Protocol: q.Get("protocol"), Outcome: q.Get("outcome"), RequestID: q.Get("request_id"), KeyID: q.Get("key_id")}
	if q.Has("window") {
		span := metricWindows[q.Get("window")]
		if q.Get("window") == "7d" {
			span = 7 * 24 * time.Hour
		}
		if span == 0 || len(q["window"]) != 1 || q.Has("since") || q.Has("until") {
			return f, false
		}
		f.Until = liveUntil()
		f.Since = f.Until.Add(-span)
	}
	for k, dst := range map[string]*time.Time{"since": &f.Since, "until": &f.Until} {
		if q.Has(k) {
			value, ok := timeBound(q[k])
			if !ok {
				return f, false
			}
			*dst = value
		}
	}
	for k, dst := range map[string]*int{"limit": &f.Limit, "offset": &f.Offset} {
		if q.Has(k) {
			n, err := strconv.Atoi(q.Get(k))
			if err != nil || n < 0 || (k == "limit" && n == 0) {
				return f, false
			}
			*dst = n
		}
	}
	return f, f.Since.IsZero() || f.Until.IsZero() || f.Since.Before(f.Until)
}

func (g *Gateway) listRequests(w http.ResponseWriter, r *http.Request) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	f, ok := requestFilter(q)
	if err != nil || !ok {
		reject(w, 400)
		return
	}
	respond(w, 200, struct {
		telemetry.Page
		Capacity int    `json:"capacity"`
		Dropped  uint64 `json:"dropped"`
	}{g.history.Query(f), telemetry.DefaultHistoryCapacity, g.db.DroppedRequests()})
}
