package gateway

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func (g *Gateway) testModel(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Model        string `json:"model"`
		Revision     uint64 `json:"revision"`
		ConfirmUsage bool   `json:"confirm_usage"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !in.ConfirmUsage || !identifier.MatchString(in.Model) {
		reject(w, 400)
		return
	}
	id := r.PathValue("id")
	g.mu.RLock()
	seat, finish := g.pool.TryModelCheck(id, in.Model, in.Revision)
	if finish == nil {
		g.mu.RUnlock()
		reject(w, 409)
		return
	}
	target := g.backends.Target(seat, in.Model, id)
	g.mu.RUnlock()
	// A registration change requires a drained, idle instance. This lease
	// protects the selected endpoint until its result is applied.
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	err := turn.ErrUnavailable
	defer func() {
		if finish != nil {
			finish(turn.ErrUnavailable)
		}
	}()
	if target != nil && target.CheckModel != nil {
		err = target.CheckModel(ctx, in.Model)
	}
	result := finish(err)
	finish = nil
	if errors.Is(err, turn.ErrQuota) && g.persistPause(seat) != nil {
		reject(w, 503)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, 200, result)
}
