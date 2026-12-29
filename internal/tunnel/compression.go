package tunnel

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"

	"github.com/Eleanor1018/NoraAPI/internal/auth"
)

const (
	gzipProtocol  = "nora.turn-gzip.v1"
	gzipThreshold = 8 << 10
	maxTurnBytes  = 16 << 20 // Same decoded limit as worker.Handler.
)

// Match worker.Identity.runPath, including the multi-model grant digest.
var runPath = regexp.MustCompile(`^/internal/(run|subscriptions/[a-z0-9_-]+/run(/[a-f0-9]{64})?)$`)

func isTurn(r *http.Request) bool {
	return r.Method == http.MethodPost && r.URL.RawQuery == "" && runPath.MatchString(r.URL.EscapedPath()) &&
		r.Header.Get("Content-Type") == "application/json"
}

// worker.Client supplies a buffered JSON body. Only encode that body, with a
// fresh gzip stream per turn. Decide on the wire format before dispatch.
func encodeTurn(r *http.Request) (*http.Request, error) {
	if r.ContentLength < gzipThreshold || r.ContentLength > maxTurnBytes || r.Body == nil ||
		r.GetBody == nil || len(r.Header.Values("Content-Encoding")) != 0 || !isTurn(r) {
		return r, nil
	}
	defer r.Body.Close()
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	gz, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	n, err := io.Copy(gz, io.LimitReader(r.Body, r.ContentLength+1))
	if err != nil {
		return nil, err
	}
	if n != r.ContentLength {
		return nil, errors.New("turn body length mismatch")
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	req := r.Clone(r.Context())
	req.GetBody = nil
	if int64(buf.Len()) >= n {
		req.Body, err = r.GetBody()
		return req, err
	}
	req.Header.Set("Content-Encoding", "gzip")
	setBody(req, buf.Bytes())
	return req, nil
}

func setBody(r *http.Request, b []byte) {
	r.Body = io.NopCloser(bytes.NewReader(b))
	r.ContentLength = int64(len(b))
	r.Header.Set("Content-Length", strconv.Itoa(len(b)))
}

func decodeTurns(next http.Handler, secret string, negotiated bool) http.Handler {
	key := auth.Key(secret)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if enc := r.Header.Values("Content-Encoding"); len(enc) != 0 {
			if auth.From(r) != key {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if !negotiated || len(enc) != 1 || enc[0] != "gzip" || !isTurn(r) {
				w.WriteHeader(http.StatusUnsupportedMediaType)
				return
			}
			if !decodeTurn(r) {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// Validate one complete member, including its checksum, before dispatch.
// The worker's JSON decoder may finish before it reads a gzip trailer.
func decodeTurn(r *http.Request) bool {
	if r.ContentLength <= 0 || r.ContentLength > maxTurnBytes {
		return false
	}
	defer r.Body.Close()
	wire := &io.LimitedReader{R: r.Body, N: r.ContentLength + 1}
	src := bufio.NewReader(wire)
	gz, err := gzip.NewReader(src)
	if err != nil {
		return false
	}
	defer gz.Close()
	gz.Multistream(false)
	raw, err := io.ReadAll(io.LimitReader(gz, maxTurnBytes+1))
	if err != nil || len(raw) > maxTurnBytes {
		return false
	}
	if _, err := src.ReadByte(); err != io.EOF || wire.N != 1 {
		return false
	}
	r.Header.Del("Content-Encoding")
	setBody(r, raw)
	return true
}
