package backend

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/Eleanor1018/NoraAPI/internal/backend/api"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
)

// Direct sends native JSON without forwarding any client-selected headers,
// host, path or query. The upstream secret is scoped to this adapter.
func Direct(baseURL, secret string, route Route) (Endpoint, error) {
	// Guard common copy/paste mistakes without restricting compatible proxies.
	if u, err := url.Parse(baseURL); err == nil {
		host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
		if (route.Protocol == Anthropic && (host == "api.openai.com" || host == "generativelanguage.googleapis.com")) ||
			(route.Protocol == Gemini && (host == "api.openai.com" || host == "api.anthropic.com")) {
			return Endpoint{}, errors.New("native protocol does not match vendor host")
		}
	}
	client, err := api.New(baseURL, secret)
	if err != nil {
		return Endpoint{}, err
	}
	return Endpoint{Execute: func(w http.ResponseWriter, r *http.Request, body []byte, _ *telemetry.Record) error {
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
