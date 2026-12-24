// Package api forwards validated HTTP requests to an upstream model API over
// HTTPS (or literal loopback HTTP for tests).
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

const (
	defaultMaxJSONBytes = 16 << 20 // 16 MiB
	sseBufferBytes      = 32 << 10 // 32 KiB
	maxSSEProbeBytes    = 1024
	anthropicVersion    = "2023-06-01"
	maxModelNameBytes   = 128
)

type authKind uint8

const (
	authInvalid authKind = iota
	authBearer
	authAnthropic
	authGemini
)

// Shared transport with explicit timeouts, no environment proxy, and no
// redirects or automatic application-level retries.
var defaultTransport = &http.Transport{
	Proxy: nil,
	DialContext: (&net.Dialer{
		Timeout:   30 * time.Second,
		KeepAlive: 30 * time.Second,
	}).DialContext,
	ForceAttemptHTTP2:     true,
	MaxIdleConns:          100,
	MaxIdleConnsPerHost:   32,
	IdleConnTimeout:       90 * time.Second,
	TLSHandshakeTimeout:   10 * time.Second,
	ExpectContinueTimeout: 1 * time.Second,
}

var defaultHTTPClient = &http.Client{
	Transport: defaultTransport,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// Client forwards protocol requests to a fixed upstream API base URL.
type Client struct {
	baseURL      string
	secret       string
	httpClient   *http.Client
	maxJSONBytes int64
}

// New constructs an upstream API forwarding client for baseURL (which includes
// the upstream prefix such as /v1 or /v1beta, with an optional trailing slash)
// and an upstream API secret.
func New(baseURL, secret string) (*Client, error) {
	normalized, err := parseBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	if !validSecret(secret) {
		return nil, errors.New("api: invalid upstream secret")
	}
	return &Client{
		baseURL:      normalized,
		secret:       secret,
		httpClient:   defaultHTTPClient,
		maxJSONBytes: defaultMaxJSONBytes,
	}, nil
}

// Forward posts body to the upstream endpoint for protocol ("responses" or
// "chat_completions") and writes a validated JSON or streaming SSE response to
// w. Nothing is written to w before either a complete valid JSON response or
// the start of a valid SSE stream is received.
func (c *Client) Forward(ctx context.Context, w http.ResponseWriter, protocol string, body []byte) error {
	endpointPath, ok := protocolPath(protocol)
	return c.forward(ctx, w, endpointPath, authBearer, ok, body, nil)
}

// ForwardNative posts body to a native provider endpoint for protocol
// ("anthropic" or "gemini") and writes a validated JSON or streaming SSE
// response to w. Nothing is written to w before either a complete valid JSON
// response or the start of a valid SSE stream is received.
func (c *Client) ForwardNative(ctx context.Context, w http.ResponseWriter, protocol string, model string, stream bool, body []byte) error {
	endpointPath, auth, ok := nativeEndpoint(protocol, model, stream)
	return c.forward(ctx, w, endpointPath, auth, ok, body, nil)
}

func (c *Client) forward(ctx context.Context, w http.ResponseWriter, endpointPath string, auth authKind, validRoute bool, body []byte, beta []string) error {
	if c == nil || c.baseURL == "" || c.secret == "" || w == nil {
		return turn.ErrUnavailable
	}
	if ctx == nil || !validRoute {
		return turn.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+endpointPath, bytes.NewReader(body))
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return turn.ErrUnavailable
	}
	req.ContentLength = int64(len(body))
	req.GetBody = nil
	switch auth {
	case authBearer:
		req.Header.Set("Authorization", "Bearer "+c.secret)
	case authAnthropic:
		req.Header.Set("x-api-key", c.secret)
		req.Header.Set("anthropic-version", anthropicVersion)
		for _, flag := range beta {
			req.Header.Add("Anthropic-Beta", flag)
		}
	case authGemini:
		req.Header.Set("x-goog-api-key", c.secret)
	default:
		return turn.ErrInvalid
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")

	hc := c.httpClient
	if hc == nil {
		hc = defaultHTTPClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return turn.ErrUnavailable
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return mapStatusError(resp)
	}

	mediaType, ok := parseResponseType(resp.Header)
	if !ok {
		return turn.ErrUnavailable
	}

	switch mediaType {
	case "application/json":
		return c.forwardJSON(ctx, w, resp)
	case "text/event-stream":
		return streamSSE(ctx, w, resp.Body)
	default:
		return turn.ErrUnavailable
	}
}

func (c *Client) jsonLimit() int64 {
	if c.maxJSONBytes > 0 {
		return c.maxJSONBytes
	}
	return defaultMaxJSONBytes
}

func (c *Client) forwardJSON(ctx context.Context, w http.ResponseWriter, resp *http.Response) error {
	limit := c.jsonLimit()
	if resp.ContentLength > limit {
		return turn.ErrUnavailable
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return turn.ErrUnavailable
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if int64(len(data)) > limit || !validJSONObject(data) {
		return turn.ErrUnavailable
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(data); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return turn.ErrUnavailable
	}
	return nil
}

func streamSSE(ctx context.Context, w http.ResponseWriter, body io.Reader) error {
	buf := make([]byte, sseBufferBytes)
	var probe []byte
	for {
		n, readErr := body.Read(buf)
		if err := ctx.Err(); err != nil {
			return err
		}
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return turn.ErrUnavailable
		}
		if n > 0 {
			probe = append(probe, buf[:n]...)
			switch probeSSEStart(probe) {
			case sseProbeValid:
				rc := http.NewResponseController(w)
				w.Header().Set("Content-Type", "text/event-stream")
				w.Header().Set("Cache-Control", "no-cache")
				w.Header().Set("X-Accel-Buffering", "no")
				w.WriteHeader(http.StatusOK)
				if err := writeAndFlush(w, rc, probe); err != nil {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					return turn.ErrUnavailable
				}
				if errors.Is(readErr, io.EOF) {
					return nil
				}
				probe = nil
				return copySSE(ctx, w, rc, body, buf)
			case sseProbeInvalid:
				return turn.ErrUnavailable
			case sseProbeNeedMore:
				if len(probe) >= maxSSEProbeBytes {
					return turn.ErrUnavailable
				}
			}
		}
		if errors.Is(readErr, io.EOF) {
			return turn.ErrUnavailable
		}
	}
}

func copySSE(ctx context.Context, w http.ResponseWriter, rc *http.ResponseController, body io.Reader, buf []byte) error {
	for {
		n, readErr := body.Read(buf)
		if n > 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := writeAndFlush(w, rc, buf[:n]); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return turn.ErrUnavailable
			}
		}
		if readErr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return turn.ErrUnavailable
		}
	}
}

func writeAndFlush(w http.ResponseWriter, rc *http.ResponseController, p []byte) error {
	if _, err := w.Write(p); err != nil {
		return err
	}
	if err := rc.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return err
	}
	return nil
}

func protocolPath(protocol string) (string, bool) {
	switch protocol {
	case "responses":
		return "/responses", true
	case "chat_completions":
		return "/chat/completions", true
	default:
		return "", false
	}
}

func nativeEndpoint(protocol, model string, stream bool) (string, authKind, bool) {
	switch protocol {
	case "anthropic":
		return "/messages", authAnthropic, true
	case "gemini":
		if !validModelName(model) {
			return "", authInvalid, false
		}
		if stream {
			return "/models/" + model + ":streamGenerateContent?alt=sse", authGemini, true
		}
		return "/models/" + model + ":generateContent", authGemini, true
	default:
		return "", authInvalid, false
	}
}

func validModelName(model string) bool {
	if len(model) == 0 || len(model) > maxModelNameBytes || !isASCIIAlphaNum(model[0]) {
		return false
	}
	for i := 1; i < len(model); i++ {
		b := model[i]
		if isASCIIAlphaNum(b) || b == '_' || b == '-' {
			continue
		}
		if b == '.' {
			if model[i-1] == '.' {
				return false
			}
			continue
		}
		return false
	}
	return true
}

func isASCIIAlphaNum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func mapStatusError(resp *http.Response) error {
	switch resp.StatusCode {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return turn.ErrUpstreamInvalid
	case http.StatusTooManyRequests:
		delay := time.Second
		v := resp.Header.Get("Retry-After")
		if seconds, err := strconv.Atoi(v); err == nil && seconds > 0 {
			delay = time.Duration(min(seconds, 3600)) * time.Second
		} else if date, err := http.ParseTime(v); err == nil {
			delay = max(time.Second, min(time.Until(date), time.Hour))
		}
		return &turn.RateLimit{After: delay}
	default:
		return turn.ErrUnavailable
	}
}

func parseResponseType(h http.Header) (string, bool) {
	for _, ce := range h.Values("Content-Encoding") {
		if ce = strings.TrimSpace(ce); ce != "" && !strings.EqualFold(ce, "identity") {
			return "", false
		}
	}
	values := h.Values("Content-Type")
	if len(values) != 1 {
		return "", false
	}
	mediaType, params, err := mime.ParseMediaType(values[0])
	if err != nil {
		return "", false
	}
	if cs := params["charset"]; cs != "" && !strings.EqualFold(cs, "utf-8") && !strings.EqualFold(cs, "utf8") {
		return "", false
	}
	switch mediaType {
	case "application/json", "text/event-stream":
		return mediaType, true
	default:
		return "", false
	}
}

func validJSONObject(data []byte) bool {
	trimmed := bytes.TrimLeft(data, " \t\r\n")
	return len(trimmed) > 0 && trimmed[0] == '{' && json.Valid(data)
}

type sseProbeResult int

const (
	sseProbeNeedMore sseProbeResult = iota
	sseProbeValid
	sseProbeInvalid
)

var (
	utf8BOM       = []byte{0xEF, 0xBB, 0xBF}
	sseFieldNames = [][]byte{
		[]byte("data"),
		[]byte("event"),
		[]byte("id"),
		[]byte("retry"),
	}
)

func probeSSEStart(buf []byte) sseProbeResult {
	if len(buf) == 0 {
		return sseProbeNeedMore
	}
	if buf[0] == utf8BOM[0] {
		if len(buf) < len(utf8BOM) {
			if bytes.HasPrefix(utf8BOM, buf) {
				return sseProbeNeedMore
			}
			return sseProbeInvalid
		}
		if !bytes.HasPrefix(buf, utf8BOM) {
			return sseProbeInvalid
		}
		buf = buf[len(utf8BOM):]
	}
	for len(buf) > 0 && (buf[0] == '\r' || buf[0] == '\n') {
		buf = buf[1:]
	}
	if len(buf) == 0 {
		return sseProbeNeedMore
	}
	if buf[0] == ':' {
		return sseProbeValid
	}
	for _, field := range sseFieldNames {
		if len(buf) <= len(field) {
			if bytes.HasPrefix(field, buf) {
				return sseProbeNeedMore
			}
			continue
		}
		if bytes.HasPrefix(buf, field) {
			next := buf[len(field)]
			if next == ':' || next == '\n' || next == '\r' {
				return sseProbeValid
			}
			return sseProbeInvalid
		}
	}
	return sseProbeInvalid
}

func parseBaseURL(raw string) (string, error) {
	if raw == "" || strings.TrimSpace(raw) != raw || strings.ContainsAny(raw, " \t\r\n?#\\") {
		return "", errors.New("api: invalid base URL")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", errors.New("api: invalid base URL")
	}
	if u.Opaque != "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" {
		return "", errors.New("api: base URL must not contain userinfo, query or fragment")
	}
	host := u.Hostname()
	if u.Host == "" || host == "" || strings.ContainsAny(u.Host, "% ") {
		return "", errors.New("api: base URL must include a valid host")
	}
	if strings.HasPrefix(u.Host, "[") {
		addr, err := netip.ParseAddr(host)
		if err != nil || !addr.Is6() || addr.Is4In6() || addr.Zone() != "" {
			return "", errors.New("api: base URL has invalid IPv6 host")
		}
	}
	if port := u.Port(); port != "" {
		if port[0] == '0' {
			return "", errors.New("api: base URL has invalid port")
		}
		p, err := strconv.Atoi(port)
		if err != nil || p < 1 || p > 65535 {
			return "", errors.New("api: base URL has invalid port")
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return "", errors.New("api: base URL has empty port")
	}
	switch u.Scheme {
	case "https":
	case "http":
		addr, err := netip.ParseAddr(host)
		if err != nil || addr.Zone() != "" || !addr.IsLoopback() {
			return "", errors.New("api: http base URL requires a literal loopback IP")
		}
	default:
		return "", errors.New("api: base URL must use https")
	}
	if u.RawPath != "" {
		return "", errors.New("api: base URL path must not contain escaped separators")
	}
	trimmedPath := strings.TrimSuffix(u.Path, "/")
	if strings.HasSuffix(trimmedPath, "/") {
		return "", errors.New("api: base URL path must not have repeated trailing slashes")
	}
	if trimmedPath != "" && path.Clean(trimmedPath) != trimmedPath {
		return "", errors.New("api: base URL path must be clean")
	}
	u.Path = trimmedPath
	return u.String(), nil
}

func validSecret(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x21 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// Messages keeps the provider's optional beta opt-ins, never its caller credentials.
func (c *Client) Messages(ctx context.Context, w http.ResponseWriter, body []byte, count bool, beta []string) error {
	path := "/messages"
	if count {
		path += "/count_tokens"
	}
	return c.forward(ctx, w, path, authAnthropic, true, body, beta)
}
