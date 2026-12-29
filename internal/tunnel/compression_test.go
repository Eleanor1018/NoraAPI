package tunnel

import (
	"bytes"
	"compress/gzip"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTurnRequest(t *testing.T, data []byte) *http.Request {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://runner.invalid/internal/run", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Authorization", "Bearer example")
	r.Header.Set("Content-Type", "application/json")
	return r
}

func TestTurnEncoding(t *testing.T) {
	data := []byte(`{"model":"m","instructions":"` + strings.Repeat("x", gzipThreshold) + `"}`)
	for _, path := range []string{
		"/internal/run",
		"/internal/subscriptions/antigravity/run",
		"/internal/subscriptions/codex/run/" + strings.Repeat("a", 64),
	} {
		r := newTurnRequest(t, data)
		r.URL.Path = path
		wire, err := encodeTurn(r)
		if err != nil {
			t.Fatal(err)
		}
		if wire.Header.Get("Content-Encoding") != "gzip" || wire.GetBody != nil || r.Header.Get("Content-Encoding") != "" {
			t.Fatal("incorrect wire encoding or changed original request", path)
		}
		handler := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.Header.Get("Content-Encoding") != "" || req.ContentLength != int64(len(data)) ||
				req.Header.Get("Authorization") != "Bearer example" || req.URL.Path != path {
				t.Fatal("incorrect decoded request", path)
			}
			got, err := io.ReadAll(req.Body)
			if err != nil || !bytes.Equal(got, data) {
				t.Fatal("turn data changed", err)
			}
			w.WriteHeader(204)
		})
		w := httptest.NewRecorder()
		decodeTurns(handler, "example", true).ServeHTTP(w, wire)
		if w.Code != 204 {
			t.Fatal("request rejected", w.Code)
		}
	}
}

func TestTurnEncodingBypass(t *testing.T) {
	for name, change := range map[string]func(*http.Request){
		"small":   func(r *http.Request) { r.ContentLength = gzipThreshold - 1 },
		"unknown": func(r *http.Request) { r.ContentLength = -1 },
		"large":   func(r *http.Request) { r.ContentLength = maxTurnBytes + 1 },
		"stream":  func(r *http.Request) { r.GetBody = nil },
		"probe":   func(r *http.Request) { r.URL.Path = "/internal/health" },
		"method":  func(r *http.Request) { r.Method = "GET" },
		"suffix":  func(r *http.Request) { r.URL.Path = "/internal/subscriptions/codex/run/other" },
		"encoded": func(r *http.Request) { r.Header.Set("Content-Encoding", "br") },
		"type":    func(r *http.Request) { r.Header.Set("Content-Type", "application/octet-stream") },
	} {
		t.Run(name, func(t *testing.T) {
			r := newTurnRequest(t, bytes.Repeat([]byte("a"), gzipThreshold))
			change(r)
			got, err := encodeTurn(r)
			if err != nil || got != r {
				t.Fatal("request should pass through unchanged", err)
			}
		})
	}

	// Incompressible input must be sent once in plain form.
	raw := make([]byte, gzipThreshold)
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range raw {
		raw[i] = byte(rng.Uint32())
	}
	r, err := encodeTurn(newTurnRequest(t, raw))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	got, err := io.ReadAll(r.Body)
	if err != nil || r.Header.Get("Content-Encoding") != "" || !bytes.Equal(got, raw) {
		t.Fatal("unexpected expansion or lost body", err)
	}
}

func gzipBody(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestRejectInvalidCompressedTurns(t *testing.T) {
	good := gzipBody(t, []byte(`{"model":"m"}`))
	badCRC := bytes.Clone(good)
	badCRC[len(badCRC)-8] ^= 1
	// Even a complete JSON object at the start must not reach the worker
	// before the full size and checksum have been verified.
	large := bytes.Repeat([]byte(" "), maxTurnBytes+1)
	copy(large, `{"model":"m"}`)
	for _, tc := range []struct {
		name   string
		body   []byte
		change func(*http.Request)
		status int
	}{
		{"unnegotiated", good, nil, 415},
		{"auth before gzip", []byte("invalid"), func(r *http.Request) { r.Header.Del("Authorization") }, 401},
		{"duplicate", good, func(r *http.Request) { r.Header.Add("Content-Encoding", "gzip") }, 415},
		{"other coding", good, func(r *http.Request) { r.Header.Set("Content-Encoding", "br") }, 415},
		{"wrong path", good, func(r *http.Request) { r.URL.Path = "/internal/health" }, 415},
		{"wire limit", good, func(r *http.Request) { r.ContentLength = maxTurnBytes + 1 }, 400},
		{"unknown length", good, func(r *http.Request) { r.ContentLength = -1 }, 400},
		{"understated length", good, func(r *http.Request) { r.ContentLength-- }, 400},
		{"overstated length", good, func(r *http.Request) { r.ContentLength++ }, 400},
		{"invalid", []byte("invalid"), nil, 400},
		{"checksum", badCRC, nil, 400},
		{"truncated", good[:len(good)-1], nil, 400},
		{"trailing", append(bytes.Clone(good), 0), nil, 400},
		{"second member", bytes.Repeat(good, 2), nil, 400},
		{"decoded limit", gzipBody(t, large), nil, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newTurnRequest(t, tc.body)
			r.Header.Set("Content-Encoding", "gzip")
			if tc.change != nil {
				tc.change(r)
			}
			w := httptest.NewRecorder()
			next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("dispatched invalid turn") })
			decodeTurns(next, "example", tc.name != "unnegotiated").ServeHTTP(w, r)
			if w.Code != tc.status {
				t.Fatalf("got %d, want %d", w.Code, tc.status)
			}
		})
	}
}
