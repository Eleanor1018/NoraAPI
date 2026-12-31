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
			w.observer.Feed(b)
		} else {
			w.observer.JSON(b)
		}
		if n == len(b) && w.observer.HasContent() {
			w.record.MarkContent()
		}
	}
	return n, err
}

func (w *responseWriter) FlushError() error {
	err := http.NewResponseController(w.ResponseWriter).Flush()
	if err != nil && !errors.Is(err, http.ErrNotSupported) {
		w.writeErr = err
	}
	return err
}

func (g *Gateway) begin(w http.ResponseWriter, r *http.Request, seat, protocol string) *responseWriter {
	rec := telemetry.Record{ID: rand.Text(), StartedAt: time.Now(), Seat: seat, Protocol: protocol, Outcome: telemetry.Rejected, Transport: "rejected", Reason: "invalid_request"}
	digest := auth.Platform(r)
	g.mu.RLock()
	if k := g.keys[digest]; k != nil {
		rec.KeyID = k.ID
	}
	g.mu.RUnlock()
	w.Header().Set("X-Request-ID", rec.ID)
	return &responseWriter{ResponseWriter: w, record: rec}
}

// Finish before the lease is released so the scheduler sees the semantic
// outcome. Never inject an error into a successfully relayed native stream.
func (w *responseWriter) finish(err error) {
	rec := &w.record
	terminal := rec.Outcome == telemetry.Completed // Runner end frame
	if w.observer != nil && rec.Status == http.StatusOK {
		res := w.observer.Result()
		rec.Usage = res.Usage.Normalized(rec.Protocol != backend.Gemini)
		rec.Outcome, rec.Reason = res.Outcome, res.Reason
		terminal = res.Terminal()
	}
	if err == nil {
		rec.Transport = "complete"
		if rec.Stream && !terminal {
			rec.Transport = "eof"
		}
		return
	}
	transport, outcome, reason := w.failure(err)
	rec.Transport = transport
	if !terminal {
		rec.Outcome, rec.Reason = outcome, reason
	}
}

func (w *responseWriter) failure(err error) (transport, outcome, reason string) {
	var limit *turn.RateLimit
	switch {
	case errors.Is(err, turn.ErrModelDenied):
		return "error", telemetry.Failed, "model_denied"
	case errors.Is(err, turn.ErrQuota):
		return "error", telemetry.Failed, "quota_exhausted"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout", telemetry.Failed, "deadline_exceeded"
	case errors.Is(err, context.Canceled), w.writeErr != nil:
		return "cancelled", telemetry.Cancelled, "client_disconnected"
	case w.record.Backend == "":
		return "rejected", telemetry.Rejected, w.record.Reason
	case w.record.Reason == "empty_output":
		// The Runner sent a clean terminal frame, but no usable output.
		if w.record.Protocol == backend.Responses {
			return "complete", telemetry.Incomplete, "empty_output"
		}
		return "complete", telemetry.Failed, "empty_output"
	case errors.Is(err, turn.ErrToolBlocked):
		return "error", telemetry.Failed, "runner_tool_blocked"
	case errors.Is(err, turn.ErrUpstreamInvalid):
		return "error", telemetry.Failed, "upstream_invalid_request"
	case errors.Is(err, turn.ErrInvalid):
		return "rejected", telemetry.Rejected, "invalid_request"
	case errors.As(err, &limit):
		return "error", telemetry.Failed, "upstream_rate_limited"
	case errors.Is(err, turn.ErrBusy):
		return "error", telemetry.Failed, "upstream_busy"
	case errors.Is(err, turn.ErrUnavailable):
		return "error", telemetry.Failed, "upstream_unavailable"
	default:
		return "error", telemetry.Failed, "upstream_error"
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
