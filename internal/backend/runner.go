package backend

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/Eleanor1018/NoraAPI/internal/responses"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

// Runner applies CLI-specific validation and event translation only on
// this path. Responses sent by native APIs never pass through turn.Event.
func Runner(client worker.Client) Endpoint {
	return Endpoint{Probe: client.Healthy, Execute: func(w http.ResponseWriter, r *http.Request, body []byte, rec *telemetry.Record) error {
		r.Body = io.NopCloser(bytes.NewReader(body))
		result := turn.ErrInvalid // request rejected by the CLI protocol adapter
		responses.New(func(ctx context.Context, _ string, req turn.Request, emit turn.Emit) error {
			result = client.Run(ctx, req, func(event turn.Event) error {
				if event.Usage != nil {
					rec.Usage = *event.Usage
					return nil
				}
				if event.Delta != "" || event.Call != nil {
					rec.MarkContent()
				}
				return emit(event)
			})
			if result == nil {
				// The runner sent its end frame. A later downstream write
				// failure is a transport result, not a new model outcome.
				rec.Outcome = telemetry.Completed
			} else if ctx.Err() != nil && !errors.Is(result, turn.ErrQuota) {
				result = ctx.Err()
			}
			if errors.Is(result, turn.ErrQuota) {
				return turn.ErrBusy
			}
			return result
		}).ServeHTTP(w, r)
		return result
	}}
}
