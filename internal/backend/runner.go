package backend

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/Eleanor1018/NoraAPI/internal/responses"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

// Runner applies CLI-specific validation and event translation only on
// this path. Responses sent by native APIs never pass through turn.Event.
func Runner(client worker.Client) Endpoint {
	return Endpoint{Probe: client.Healthy, Execute: func(w http.ResponseWriter, r *http.Request, body []byte) error {
		r.Body = io.NopCloser(bytes.NewReader(body))
		result := turn.ErrInvalid // request rejected by the CLI protocol adapter
		responses.New(func(ctx context.Context, _ string, req turn.Request, emit turn.Emit) error {
			result = client.Run(ctx, req, emit)
			if ctx.Err() != nil {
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
