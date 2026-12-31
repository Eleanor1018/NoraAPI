package gateway

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/auth"
	"github.com/Eleanor1018/NoraAPI/internal/scheduler"
)

func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(dst) != nil || dec.Decode(new(any)) != io.EOF {
		reject(w, 400)
		return false
	}
	return true
}

// Serialize mutations, not reads or inference. A validated change has a
// bounded commit independent of a client disconnect during the write.
func (g *Gateway) change(r *http.Request, prepare func(*overlay) (func(), int)) int {
	g.writer.Lock()
	defer g.writer.Unlock()
	if r.Context().Err() != nil {
		return 408
	}
	next := g.state.clone()
	publish, status := prepare(&next)
	if publish == nil {
		return status
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
	defer cancel()
	if g.commit(ctx, next, publish) != nil {
		return 503
	}
	return status
}

func (g *Gateway) createSeat(w http.ResponseWriter, r *http.Request) {
	var seat seatSpec
	if !decode(w, r, &seat) {
		return
	}
	if !identifier.MatchString(seat.ID) || seat.Capacity < 1 || seat.Capacity > 65536 {
		reject(w, 400)
		return
	}
	code := g.change(r, func(s *overlay) (func(), int) {
		if g.clients[seat.ID] != nil {
			return nil, 409
		}
		s.Seats = append(s.Seats, seat)
		return func() {
			g.pool.Extend([]scheduler.Seat{{ID: seat.ID, Capacity: seat.Capacity, Managed: true}}, nil)
			g.clients[seat.ID] = g.client(seat.ID)
		}, 201
	})
	if code != 201 {
		reject(w, code)
		return
	}
	respond(w, code, seat)
}

func (g *Gateway) issueKey(w http.ResponseWriter, r *http.Request) {
	var input struct {
		policyInput
		Name    string `json:"name"`
		Seat    string `json:"seat"`
		Project string `json:"project"`
	}
	if !decode(w, r, &input) {
		return
	}
	input.Name = strings.TrimSpace(input.Name)
	if !identifier.MatchString(input.Seat) || !validName(input.Name) {
		reject(w, 400)
		return
	}
	value := "nora_" + rand.Text() + rand.Text()
	key := issuedKey{keyInfo: keyInfo{ID: "k-" + rand.Text(), Name: input.Name, Seat: input.Seat, Project: input.Project, Created: time.Now().UTC()}, Digest: auth.Key(value)}
	code := g.change(r, func(s *overlay) (func(), int) {
		if g.clients[input.Seat] == nil {
			return nil, 404
		}
		if input.Project != "" {
			p, ok := s.Projects[input.Project]
			if !ok || p.Seat != input.Seat {
				return nil, 404
			}
			if p.Paused {
				return nil, 409
			}
		}
		if !g.applyPolicy(&key.keyInfo, input.policyInput) {
			return nil, 400
		}
		s.Keys = append(s.Keys, key)
		return func() {
			g.keys[key.Digest] = newAccessKey(key.keyInfo)
			g.used[key.Digest] = true
		}, 201
	})
	if code != 201 {
		reject(w, code)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, code, struct {
		keyInfo
		Key string `json:"key"`
	}{key.keyInfo, value})
}

func (g *Gateway) revokeKey(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	code := g.change(r, func(s *overlay) (func(), int) {
		for i, k := range s.Keys {
			if k.ID != id {
				continue
			}
			if k.Revoked {
				return nil, 204
			}
			s.Keys[i].Revoked = true
			return func() {
				if live := g.keys[k.Digest]; live != nil && live.active > 0 {
					if g.revokedLeases == nil {
						g.revokedLeases = make(map[string]*keyBudget)
					}
					g.revokedLeases[k.ID] = live.keyBudget
				}
				delete(g.keys, k.Digest)
			}, 204
		}
		return nil, 404
	})
	if code != 204 {
		reject(w, code)
		return
	}
	w.WriteHeader(code)
}

// Only persisted operator-created seats are editable. Compare the value
// displayed to the operator before publishing the new limit.
func (g *Gateway) resizeSeat(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Capacity int `json:"capacity"`
		Expected int `json:"expected_capacity"`
	}
	if !decode(w, r, &input) {
		return
	}
	id := r.PathValue("id")
	if !identifier.MatchString(id) || input.Capacity < 1 || input.Capacity > 65536 || input.Expected < 1 || input.Expected > 65536 {
		reject(w, 400)
		return
	}
	code := g.change(r, func(s *overlay) (func(), int) {
		for i, seat := range s.Seats {
			if seat.ID != id {
				continue
			}
			if seat.Capacity != input.Expected {
				return nil, 409
			}
			if seat.Capacity == input.Capacity {
				return nil, 204
			}
			s.Seats[i].Capacity = input.Capacity
			return func() { g.pool.SetCapacity(id, input.Capacity) }, 204
		}
		return nil, 404
	})
	if code != 204 {
		reject(w, code)
		return
	}
	w.WriteHeader(code)
}
