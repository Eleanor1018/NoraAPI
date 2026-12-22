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
	scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if !strings.EqualFold(scheme, "Bearer") || token == "" || len(r.Header.Values("Authorization")) != 1 {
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
