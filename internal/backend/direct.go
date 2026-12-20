package backend

import (
	"net/http"

	"github.com/Eleanor1018/NoraAPI/internal/backend/api"
)

// Direct sends native JSON without forwarding any client-selected headers,
// host, path or query. The upstream secret is scoped to this adapter.
func Direct(baseURL, secret, protocol string) (Endpoint, error) {
	client, err := api.New(baseURL, secret)
	if err != nil {
		return Endpoint{}, err
	}
	return Endpoint{Execute: func(w http.ResponseWriter, r *http.Request, body []byte) error {
		return client.Forward(r.Context(), w, protocol, body)
	}}, nil
}
