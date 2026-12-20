package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/auth"
	"github.com/Eleanor1018/NoraAPI/internal/responses"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func (g *Gateway) Monitor(ctx context.Context) {
	for id, c := range g.clients {
		go func() {
			ticker := time.NewTicker(5 * time.Second)
			defer ticker.Stop()
			for {
				if g.pool.Enabled(id) {
					g.pool.Observe(id, c.Healthy(ctx))
				}
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
		}()
	}
}

func respond(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}
func reject(w http.ResponseWriter, code int) {
	respond(w, code, map[string]any{"error": map[string]string{"message": http.StatusText(code)}})
}

func (g *Gateway) client(seat string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		data := []map[string]any{}
		for _, m := range g.pool.Models(seat) {
			data = append(data, map[string]any{"object": "model", "id": m, "owned_by": "noraapi", "created": 0})
		}
		respond(w, 200, map[string]any{"object": "list", "data": data})
	})
	mux.HandleFunc("GET /v1/responses", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusUpgradeRequired) })
	mux.Handle("POST /v1/responses", responses.New(func(ctx context.Context, session string, req turn.Request, emit turn.Emit) error {
		err := g.pool.Run(ctx, seat, req.Model, session, func(id string) error {
			err := g.clients[id].Run(ctx, req, emit)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		})
		if errors.Is(err, turn.ErrQuota) {
			return turn.ErrBusy
		}
		return err
	}))
	return mux
}

func (g *Gateway) adminAPI() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /admin/api/status", func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, g.pool.Status())
	})
	mux.HandleFunc("POST /admin/api/workers/{id}/activate", func(w http.ResponseWriter, r *http.Request) {
		if !g.pool.Activate(r.PathValue("id")) {
			reject(w, http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("PUT /admin/api/workers/{id}/drain", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Draining *bool `json:"draining"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		dec.DisallowUnknownFields()
		if dec.Decode(&body) != nil || body.Draining == nil || dec.Decode(new(any)) != io.EOF {
			reject(w, 400)
			return
		}
		if !g.pool.Drain(r.PathValue("id"), *body.Draining) {
			reject(w, 404)
			return
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("POST /admin/api/seats/{id}/resume", func(w http.ResponseWriter, r *http.Request) {
		if !g.pool.ResumeSeat(r.PathValue("id")) {
			reject(w, 404)
			return
		}
		w.WriteHeader(204)
	})
	return mux
}

func (g *Gateway) Handler(web fs.FS) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	clients := map[auth.Digest]http.Handler{}
	for key, seat := range g.keys {
		clients[key] = g.client(seat)
	}
	mux.HandleFunc("/v1/", func(w http.ResponseWriter, r *http.Request) {
		h := clients[auth.From(r)]
		if h == nil {
			reject(w, 401)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
		defer cancel()
		h.ServeHTTP(w, r.WithContext(ctx))
	})
	admin := g.adminAPI()
	mux.HandleFunc("/admin/api/", func(w http.ResponseWriter, r *http.Request) {
		if auth.From(r) != g.admin {
			reject(w, 401)
			return
		}
		admin.ServeHTTP(w, r)
	})
	if web != nil {
		static := http.NewServeMux()
		static.Handle("GET /admin/", http.StripPrefix("/admin/", http.FileServerFS(web)))
		mux.Handle("/admin/", static)
		mux.Handle("GET /{$}", http.RedirectHandler("/admin/", 302))
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'")
		mux.ServeHTTP(w, r)
	})
}
