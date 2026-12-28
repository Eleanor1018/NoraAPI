// Package auth handles NoraAPI bearer credentials and local administrator sign-in.
package auth

import (
	"crypto/sha256"
	"net/http"
	"strings"
)

type Digest [sha256.Size]byte

func Key(token string) Digest { return sha256.Sum256([]byte(token)) }

func From(r *http.Request) Digest {
	return bearer(r.Header.Values("Authorization"))
}

// Admin distinguishes the session-only console proxy from direct operator
// access. The proxy strips Authorization. Mixing the two is never valid.
func Admin(r *http.Request) (key Digest, sessionOnly bool) {
	if values := r.Header.Values("X-Nora-Console-Session"); len(values) != 0 {
		if len(r.Header.Values("Authorization")) != 0 {
			return Digest{}, true
		}
		return bearer(values), true
	}
	return From(r), false
}

func bearer(values []string) Digest {
	if len(values) != 1 {
		return Digest{}
	}
	scheme, token, _ := strings.Cut(values[0], " ")
	if !strings.EqualFold(scheme, "Bearer") || token == "" {
		return Digest{}
	}
	return Key(token)
}

// Platform accepts the native header only on its own public protocol.
// Admin and runner endpoints remain exclusively Bearer-authenticated.
func Platform(r *http.Request) Digest {
	name := ""
	switch {
	case strings.HasPrefix(r.URL.Path, "/v1/messages"):
		name = "X-Api-Key"
	case strings.HasPrefix(r.URL.Path, "/v1beta/"), strings.HasPrefix(r.URL.Path, "/v1/models/"):
		name = "X-Goog-Api-Key"
	}
	if name == "" || len(r.Header.Values(name)) == 0 {
		return From(r)
	}
	if len(r.Header.Values("Authorization")) > 0 || len(r.Header.Values(name)) != 1 || r.Header.Get(name) == "" {
		return Digest{}
	}
	return Key(r.Header.Get(name))
}
