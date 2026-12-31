package gateway

import (
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/auth"
	"github.com/Eleanor1018/NoraAPI/internal/backend"
	"github.com/Eleanor1018/NoraAPI/internal/tunnel"
)

type reverseRunner struct {
	lifetime context.Context
	retire   context.CancelFunc
	id       string
	link     *tunnel.Link
	probe    func(context.Context, http.RoundTripper) (*account.Snapshot, bool)
}

func (g *Gateway) connect(w http.ResponseWriter, r *http.Request) {
	g.mu.RLock()
	digest := auth.From(r)
	runner, ok := g.reverse[digest]
	g.mu.RUnlock()
	if !ok || runner.id != r.PathValue("id") || !g.pool.Enabled(runner.id) {
		reject(w, http.StatusUnauthorized)
		return
	}
	// One snapshot per accepted connection. Link publishes its transport
	// before observe(true), and removes it before observe(false).
	var snapshot *account.Snapshot
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := context.AfterFunc(runner.lifetime, cancel)
	defer stop()
	runner.link.Accept(w, r.WithContext(ctx), func(ctx context.Context, transport http.RoundTripper) bool {
		var online bool
		snapshot, online = runner.probe(ctx, transport)
		return online
	}, func(online bool) {
		// Retiring a connection also generates a final offline event. It
		// must never change the readiness of a replacement with this ID.
		g.mu.RLock()
		defer g.mu.RUnlock()
		if g.reverse[digest].link == runner.link {
			g.pool.ObserveRunner(runner.id, snapshot, online)
		}
	})
}

func (g *Gateway) Monitor(ctx context.Context) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.monitor != nil {
		return
	}
	g.monitor = ctx
	for id, probe := range g.backends.Probes() {
		g.watch(ctx, id, probe)
	}
}

// Called with g.mu held. Cancellation fences even a late, successful probe.
func (g *Gateway) watch(parent context.Context, id string, probe backend.Probe) {
	if g.watchers == nil {
		g.watchers = map[string]context.CancelFunc{}
	}
	ctx, cancel := context.WithCancel(parent)
	g.watchers[id] = cancel
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			if g.pool.Enabled(id) {
				a, ok := probe(ctx)
				g.mu.RLock()
				if ctx.Err() == nil {
					g.pool.ObserveRunner(id, a, ok)
				}
				g.mu.RUnlock()
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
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
		names, ok := g.visibleModels(auth.Platform(r), "")
		if !ok {
			publicError(w, r, 401)
			return
		}
		data := []map[string]any{}
		for _, m := range names {
			data = append(data, map[string]any{"object": "model", "id": m, "owned_by": "noraapi", "created": 0})
		}
		respond(w, 200, map[string]any{"object": "list", "data": data})
	})
	mux.HandleFunc("GET /v1/responses", g.responsesSocket(seat))
	mux.HandleFunc("POST /v1/responses", g.dispatch(seat, backend.Responses))
	mux.HandleFunc("POST /v1/chat/completions", g.dispatch(seat, backend.Chat))
	mux.HandleFunc("POST /v1/messages", g.dispatch(seat, backend.Anthropic))
	mux.HandleFunc("POST /v1/messages/count_tokens", g.dispatch(seat, backend.Anthropic))
	for _, prefix := range []string{"/v1", "/v1beta"} {
		mux.HandleFunc("POST "+prefix+"/models/{operation}", g.dispatch(seat, backend.Gemini))
	}
	mux.HandleFunc("GET /v1beta/models", func(w http.ResponseWriter, r *http.Request) {
		names, ok := g.visibleModels(auth.Platform(r), backend.Gemini)
		if !ok {
			publicError(w, r, 401)
			return
		}
		models := []map[string]any{}
		for _, name := range names {
			models = append(models, map[string]any{"name": "models/" + name, "displayName": name, "supportedGenerationMethods": []string{"generateContent", "streamGenerateContent"}})
		}
		respond(w, 200, map[string]any{"models": models})
	})
	return mux
}

func (g *Gateway) adminAPI() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /admin/api/status", g.status)
	mux.HandleFunc("GET /admin/api/requests", g.listRequests)
	mux.HandleFunc("GET /admin/api/metrics", g.metrics)
	mux.HandleFunc("POST /admin/api/seats", g.createSeat)
	mux.HandleFunc("PUT /admin/api/seats/{id}/capacity", g.resizeSeat)
	mux.HandleFunc("POST /admin/api/projects", g.createProject)
	mux.HandleFunc("PUT /admin/api/projects/{id}", g.updateProject)
	mux.HandleFunc("POST /admin/api/keys", g.issueKey)
	mux.HandleFunc("PUT /admin/api/keys/{id}", g.updatePolicy)
	mux.HandleFunc("DELETE /admin/api/keys/{id}", g.revokeKey)
	mux.HandleFunc("POST /admin/api/backends", g.createBackend)
	mux.HandleFunc("POST /admin/api/channels", g.saveChannel)
	mux.HandleFunc("PUT /admin/api/channels/{id}", g.saveChannel)
	mux.HandleFunc("POST /admin/api/channels/{id}/test", g.testChannel)
	mux.HandleFunc("POST /admin/api/channels/{id}/disable", g.setChannelEnabled)
	mux.HandleFunc("POST /admin/api/channels/{id}/enable", g.setChannelEnabled)
	mux.HandleFunc("PUT /admin/api/workers/{id}/registration", g.changeRegistration)
	mux.HandleFunc("DELETE /admin/api/workers/{id}/registration", g.changeRegistration)
	mux.HandleFunc("POST /admin/api/workers/{id}/models/test", g.testModel)
	mux.HandleFunc("POST /admin/api/workers/{id}/activate", g.operatorAction)
	mux.HandleFunc("PUT /admin/api/workers/{id}/drain", g.operatorAction)
	mux.HandleFunc("PUT /admin/api/workers/{id}/scheduling", g.setScheduling)
	mux.HandleFunc("POST /admin/api/seats/{id}/resume", g.operatorAction)
	return mux
}

func (g *Gateway) Handler(web fs.FS) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /internal/runners/{id}/connect", g.connect)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	public := func(w http.ResponseWriter, r *http.Request) {
		digest := auth.Platform(r)
		g.mu.RLock()
		var h http.Handler
		if k, _ := g.authorize(digest, ""); k != nil {
			h = g.clients[k.Seat]
		}
		g.mu.RUnlock()
		if h == nil {
			publicError(w, r, 401)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
		defer cancel()
		h.ServeHTTP(w, r.WithContext(ctx))
	}
	mux.HandleFunc("/v1/", public)
	mux.HandleFunc("/v1beta/", public)
	g.mountAdmin(mux)
	if web != nil {
		static := http.NewServeMux()
		static.Handle("GET /admin/", http.StripPrefix("/admin/", http.FileServerFS(web)))
		mux.Handle("/admin/", static)
		mux.Handle("GET /{$}", http.RedirectHandler("/admin/", 302))
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		mux.ServeHTTP(w, r)
	})
}
