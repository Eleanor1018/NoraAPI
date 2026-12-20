// Package auth handles NoraAPI bearer credentials only.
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
