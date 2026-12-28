package gateway

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/Eleanor1018/NoraAPI/internal/responses"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// Keep client SDK errors in the selected protocol. Never include the upstream
// body or an upstream credential failure in the response.
func protocolError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, turn.ErrQuota) {
		err = turn.ErrBusy
	}
	var limit *turn.RateLimit
	if errors.As(err, &limit) && limit.After > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(limit.After.Seconds()))))
	}
	if isMessages(r.URL.Path) || isGemini(r.URL.Path) {
		publicError(w, r, responses.StatusCode(err))
		return
	}
	responses.WriteError(w, err)
}

func isMessages(path string) bool {
	return path == "/v1/messages" || path == "/v1/messages/count_tokens"
}
func isGemini(path string) bool {
	return strings.HasPrefix(path, "/v1beta/") || strings.HasPrefix(path, "/v1/models/")
}

func publicError(w http.ResponseWriter, r *http.Request, code int) {
	var anthropic, google string
	switch code {
	case 400:
		anthropic, google = "invalid_request_error", "INVALID_ARGUMENT"
	case 401:
		anthropic, google = "authentication_error", "UNAUTHENTICATED"
	case 404:
		anthropic, google = "not_found_error", "NOT_FOUND"
	case 413:
		anthropic, google = "request_too_large", "INVALID_ARGUMENT"
	case 429:
		anthropic, google = "rate_limit_error", "RESOURCE_EXHAUSTED"
	case 503:
		anthropic, google = "overloaded_error", "UNAVAILABLE"
	case 504:
		anthropic, google = "timeout_error", "DEADLINE_EXCEEDED"
	default:
		anthropic, google = "api_error", "INTERNAL"
	}
	switch {
	case isMessages(r.URL.Path):
		respond(w, code, map[string]any{"type": "error", "error": map[string]string{"type": anthropic, "message": http.StatusText(code)}})
	case isGemini(r.URL.Path):
		respond(w, code, map[string]any{"error": map[string]any{"code": code, "status": google, "message": http.StatusText(code)}})
	default:
		reject(w, code)
	}
}
