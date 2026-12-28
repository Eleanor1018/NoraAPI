package gateway

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/Eleanor1018/NoraAPI/internal/bridge"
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
	switch {
	case isMessages(r.URL.Path):
		respond(w, code, bridge.AnthropicError(code))
	case isGemini(r.URL.Path):
		respond(w, code, bridge.GeminiError(code))
	default:
		reject(w, code)
	}
}
