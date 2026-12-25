package gateway

import (
	"crypto/rand"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Eleanor1018/NoraAPI/internal/auth"
)

type project struct {
	ID     string `json:"id"`
	Seat   string `json:"seat"`
	Name   string `json:"name"`
	Paused bool   `json:"paused"`
}

func validName(name string) bool {
	return name != "" && utf8.RuneCountInString(name) <= 80 && strings.IndexFunc(name, unicode.IsControl) < 0
}

func (s overlay) saveProject(p project, status int) (func(), int) {
	if !validName(p.Name) {
		return nil, 400
	}
	for _, other := range s.Projects {
		if p.ID != other.ID && p.Seat == other.Seat && p.Name == other.Name {
			return nil, 409
		}
	}
	s.Projects[p.ID] = p
	return func() {}, status
}

func (g *Gateway) createProject(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Seat string `json:"seat"`
		Name string `json:"name"`
	}
	if !decode(w, r, &input) {
		return
	}
	p := project{ID: "p-" + rand.Text(), Seat: input.Seat, Name: strings.TrimSpace(input.Name)}
	code := g.change(r, func(s *overlay) (func(), int) {
		if g.clients[p.Seat] == nil {
			return nil, 404
		}
		return s.saveProject(p, 201)
	})
	if code != 201 {
		reject(w, code)
		return
	}
	respond(w, 201, p)
}

// Ownership and identity are permanent. Renaming does not invalidate affinity.
func (g *Gateway) updateProject(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name   *string `json:"name"`
		Paused *bool   `json:"paused"`
	}
	if !decode(w, r, &input) {
		return
	}
	code := g.change(r, func(s *overlay) (func(), int) {
		p, ok := s.Projects[r.PathValue("id")]
		if !ok {
			return nil, 404
		}
		if input.Name == nil && input.Paused == nil {
			return nil, 400
		}
		if input.Name != nil {
			p.Name = strings.TrimSpace(*input.Name)
		}
		if input.Paused != nil {
			p.Paused = *input.Paused
		}
		return s.saveProject(p, 204)
	})
	if code != 204 {
		reject(w, code)
		return
	}
	w.WriteHeader(code)
}

// The caller holds g.mu. Only non-revoked credentials have a runtime entry.
func (g *Gateway) authorize(digest auth.Digest) (*accessKey, string) {
	k := g.keys[digest]
	if k == nil {
		return nil, "key_revoked"
	}
	if k.Project != "" && g.state.Projects[k.Project].Paused {
		return nil, "project_paused"
	}
	return k, ""
}

func (k keyInfo) session(hint string) string {
	if hint == "" || k.Project == "" {
		return hint
	}
	// SessionHint rejects control characters. A legacy hint cannot collide
	// with a project namespace. Empty hints must remain unserialized.
	return k.Project + "\x00" + hint
}
