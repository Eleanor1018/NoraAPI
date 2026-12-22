package gateway

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/auth"
	"github.com/Eleanor1018/NoraAPI/internal/backend"
	"github.com/Eleanor1018/NoraAPI/internal/observe"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// A response has one writer and one owner until dispatch returns. The direct
// adapter writes one complete JSON object or a succession of raw SSE fragments.
type responseWriter struct {
	http.ResponseWriter
	record   telemetry.Record
	observer *observe.Observer
	writeErr error
}

func (w *responseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *responseWriter) WriteHeader(code int) {
	if w.record.Status == 0 {
		w.record.Status = code
		w.record.Stream = strings.HasPrefix(w.Header().Get("Content-Type"), "text/event-stream")
	}
	w.ResponseWriter.WriteHeader(code)
}
func (w *responseWriter) Write(b []byte) (int, error) {
	if w.record.Status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	n, err := w.ResponseWriter.Write(b)
	if err != nil {
		w.writeErr = err
	}
	if w.observer != nil && w.record.Status == http.StatusOK {
		if w.record.Stream {
			w.observer.Feed(b[:n])
		} else {
			w.observer.JSON(b[:n])
		}
		if w.observer.HasContent() {
			w.record.MarkContent()
		}
	}
	return n, err
}

func (g *Gateway) begin(w http.ResponseWriter, r *http.Request, seat, protocol string) *responseWriter {
	rec := telemetry.Record{ID: rand.Text(), StartedAt: time.Now(), Seat: seat, Protocol: protocol, Outcome: telemetry.Rejected, Transport: "rejected", Reason: "invalid_request"}
	digest := auth.Platform(r)
	g.mu.RLock()
	rec.KeyID = g.keyIDs[digest]
	g.mu.RUnlock()
	w.Header().Set("X-Request-ID", rec.ID)
	return &responseWriter{ResponseWriter: w, record: rec}
}

// Finish before the lease is released so the scheduler sees the semantic
// outcome. Never inject an error into a successfully relayed native stream.
func (w *responseWriter) finish(err error) {
	rec := &w.record
	if w.observer != nil && rec.Status == http.StatusOK {
		res := w.observer.Result()
		rec.Usage, rec.Outcome, rec.Reason = res.Usage.Normalized(rec.Protocol != backend.Gemini), res.Outcome, res.Reason
		rec.Transport = "complete"
		if rec.Stream && res.Reason == "missing_terminal" {
			rec.Transport = "eof"
		}
	} else if err == nil {
		rec.Outcome, rec.Transport, rec.Reason = telemetry.Completed, "complete", ""
	}
	if err == nil {
		return
	}
	switch {
	case errors.Is(err, context.Canceled), w.writeErr != nil:
		rec.Outcome, rec.Transport, rec.Reason = telemetry.Cancelled, "cancelled", "client_disconnected"
	case errors.Is(err, context.DeadlineExceeded):
		rec.Outcome, rec.Transport, rec.Reason = telemetry.Failed, "timeout", "deadline_exceeded"
	case rec.Backend == "":
		rec.Outcome, rec.Transport = telemetry.Rejected, "rejected"
	case errors.Is(err, turn.ErrInvalid):
		rec.Outcome, rec.Transport = telemetry.Rejected, "rejected"
		if rec.Reason == "" {
			rec.Reason = "invalid_request"
		}
	default:
		rec.Outcome, rec.Transport, rec.Reason = telemetry.Failed, "error", "upstream_error"
		switch {
		case errors.Is(err, turn.ErrQuota):
			rec.Reason = "quota_exhausted"
		case errors.Is(err, turn.ErrBusy):
			rec.Reason = "upstream_busy"
		case errors.Is(err, turn.ErrUnavailable):
			rec.Reason = "upstream_unavailable"
		}
	}
}

func (g *Gateway) saveRequest(w *responseWriter) {
	rec := w.record
	rec.DurationMS = time.Since(rec.StartedAt).Milliseconds()
	rec.StartedAt = rec.StartedAt.UTC()
	// Match persisted ordering even when many leases end together.
	g.logMu.Lock()
	g.history.Add(rec)
	g.db.EnqueueRequest(rec)
	g.logMu.Unlock()
}
