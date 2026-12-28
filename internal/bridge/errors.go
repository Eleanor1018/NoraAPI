package bridge

import (
	"context"
	"errors"
	"net/http"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// A committed stream can only signal failure through a native error event.
// Use the same sanitized envelopes as a pre-stream HTTP rejection.
func streamStatus(err error) int {
	switch {
	case errors.Is(err, turn.ErrInvalid):
		return http.StatusBadRequest
	case errors.Is(err, turn.ErrModel):
		return http.StatusNotFound
	case errors.Is(err, context.DeadlineExceeded):
		return http.StatusGatewayTimeout
	case errors.Is(err, turn.ErrQuota), errors.Is(err, turn.ErrBusy):
		return http.StatusTooManyRequests
	default:
		return http.StatusServiceUnavailable
	}
}

func AnthropicError(code int) map[string]any {
	kind, _ := errorNames(code)
	return map[string]any{"type": "error", "error": map[string]string{"type": kind, "message": http.StatusText(code)}}
}

func GeminiError(code int) map[string]any {
	_, status := errorNames(code)
	return map[string]any{"error": map[string]any{"code": code, "status": status, "message": http.StatusText(code)}}
}

func errorNames(code int) (string, string) {
	switch code {
	case 400:
		return "invalid_request_error", "INVALID_ARGUMENT"
	case 401:
		return "authentication_error", "UNAUTHENTICATED"
	case 404:
		return "not_found_error", "NOT_FOUND"
	case 413:
		return "request_too_large", "INVALID_ARGUMENT"
	case 429:
		return "rate_limit_error", "RESOURCE_EXHAUSTED"
	case 503:
		return "overloaded_error", "UNAVAILABLE"
	case 504:
		return "timeout_error", "DEADLINE_EXCEEDED"
	default:
		return "api_error", "INTERNAL"
	}
}
