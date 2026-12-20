package backend

import (
	"net/http"
	"strings"

	"github.com/Eleanor1018/NoraAPI/internal/backend/api"
)

// Direct sends native JSON without forwarding any client-selected headers,
// host, path or query. The upstream secret is scoped to this adapter.
func Direct(baseURL, secret string, route Route) (Endpoint, error) {
	client, err := api.New(baseURL, secret)
	if err != nil {
		return Endpoint{}, err
	}
	return Endpoint{Execute: func(w http.ResponseWriter, r *http.Request, body []byte) error {
		switch route.Protocol {
		case Anthropic:
			return client.Messages(r.Context(), w, body, r.URL.Path == "/v1/messages/count_tokens", r.Header.Values("Anthropic-Beta"))
		case Gemini:
			return client.ForwardNative(r.Context(), w, Gemini, route.UpstreamModel, strings.HasSuffix(r.PathValue("operation"), ":streamGenerateContent"), body)
		default:
			return client.Forward(r.Context(), w, route.Protocol, body)
		}
	}}, nil
}
