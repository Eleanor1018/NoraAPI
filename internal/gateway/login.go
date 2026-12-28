package gateway

import (
	"mime"
	"net/http"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/auth"
	"golang.org/x/time/rate"
)

// ConfigureAccount is called before serving. A configured but unreadable file
// fails startup rather than silently changing the sign-in method.
func (g *Gateway) ConfigureAccount(path string) error {
	if path == "" {
		return nil
	}
	account, err := auth.ReadAccount(path)
	if err != nil {
		return err
	}
	g.login = &adminLogin{
		account:  account,
		attempts: rate.NewLimiter(rate.Every(2*time.Second), 10),
		slots:    make(chan struct{}, 2),
	}
	return nil
}

type adminLogin struct {
	account  *auth.Account
	sessions auth.Sessions
	attempts *rate.Limiter
	slots    chan struct{}
}

func (g *Gateway) mountAdmin(mux *http.ServeMux) {
	mode := "token"
	api := g.adminAPI()
	if g.login != nil {
		mode = "account"
		mux.Handle("POST /admin/api/login", http.NewCrossOriginProtection().Handler(http.HandlerFunc(g.login.signIn)))
		api.HandleFunc("POST /admin/api/logout", func(w http.ResponseWriter, r *http.Request) {
			key, _ := auth.Admin(r)
			g.login.sessions.Revoke(key)
			w.WriteHeader(http.StatusNoContent)
		})
	}
	mux.HandleFunc("GET /admin/api/auth", func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, map[string]string{"mode": mode})
	})
	mux.HandleFunc("/admin/api/", func(w http.ResponseWriter, r *http.Request) {
		key, sessionOnly := auth.Admin(r)
		operator := !sessionOnly && key == g.admin
		if !operator && (g.login == nil || !g.login.sessions.Valid(key)) {
			reject(w, 401)
			return
		}
		api.ServeHTTP(w, r)
	})
}

func (a *adminLogin) signIn(w http.ResponseWriter, r *http.Request) {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		reject(w, http.StatusUnsupportedMediaType)
		return
	}
	var input struct{ Account, Password string }
	if !decode(w, r, &input) {
		return
	}
	// Bound both the attempt rate and the memory used by Argon2 at peak.
	if !a.attempts.Allow() {
		reject(w, 429)
		return
	}
	select {
	case a.slots <- struct{}{}:
		defer func() { <-a.slots }()
	default:
		reject(w, 429)
		return
	}
	if !a.account.Verify(input.Account, input.Password) {
		reject(w, 401)
		return
	}
	if r.Context().Err() == nil {
		respond(w, 200, map[string]string{"token": a.sessions.Issue()})
	}
}
