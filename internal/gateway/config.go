package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/auth"
	"github.com/Eleanor1018/NoraAPI/internal/backend"
	"github.com/Eleanor1018/NoraAPI/internal/scheduler"
	"github.com/Eleanor1018/NoraAPI/internal/store"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/tunnel"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

type Config struct {
	AdminEnv    string `json:"admin_env"`
	QueueLimit  int    `json:"queue_limit"`
	WaitSeconds int    `json:"wait_seconds"`
	Seats       []struct {
		ID       string `json:"id"`
		Capacity int    `json:"capacity"`
		KeyEnv   string `json:"key_env"`
	} `json:"seats"`
	Backends []BackendConfig `json:"backends"`
	Workers  []struct {
		worker.Identity
		URL       string `json:"url"`
		SecretEnv string `json:"secret_env"`
	} `json:"workers"`
}

type ModelMapping struct {
	Model         string `json:"model"`
	UpstreamModel string `json:"upstream_model,omitempty"`
}

type BackendConfig struct {
	AntigravityMCP bool           `json:"antigravity_mcp,omitempty"`
	ClaudeSDK      bool           `json:"claude_sdk,omitempty"`
	Models         []ModelMapping `json:"models,omitempty"`
	AuthMode       string         `json:"auth_mode,omitempty"`
	BaseURL        string         `json:"base_url"`
	UpstreamModel  string         `json:"upstream_model"`
	Capacity       int            `json:"capacity"`
	RPM            int            `json:"rpm"`
	ID             string         `json:"id"`
	Seat           string         `json:"seat"`
	Model          string         `json:"model"`
	Kind           string         `json:"kind"`
	Provider       string         `json:"provider"`
	Protocol       string         `json:"protocol"`
	Connection     string         `json:"connection"`
	URL            string         `json:"url"`
	SecretEnv      string         `json:"secret_env"`
	Pending        bool           `json:"pending"`
}

type Gateway struct {
	control
	mu       sync.RWMutex
	clients  map[string]http.Handler
	monitor  context.Context
	watchers map[string]context.CancelFunc
	reverse  map[auth.Digest]reverseRunner
	admin    auth.Digest
	login    *adminLogin
	keys     map[auth.Digest]*accessKey
	history  *telemetry.History
	logMu    sync.Mutex
	backends *backend.Registry
	pool     *scheduler.Pool
}

var identifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

func Load(r io.Reader) (*Gateway, error) { return LoadState(r, nil, nil) }

func LoadState(r io.Reader, db *store.Store, data []byte) (*Gateway, error) {
	var cfg Config
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if dec.Decode(&cfg) != nil || dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("invalid gateway JSON configuration")
	}
	if cfg.QueueLimit < 0 || cfg.QueueLimit > 4096 || cfg.WaitSeconds < 1 || cfg.WaitSeconds > 120 {
		return nil, errors.New("configure queue_limit (0..4096) and wait_seconds (1..120)")
	}
	used := map[auth.Digest]bool{}
	secret := func(env string, minLength int) (string, error) {
		s := os.Getenv(env)
		if len(s) < minLength || strings.ContainsAny(s, " \r\n\t") || used[auth.Key(s)] {
			return "", fmt.Errorf("missing, short or reused secret in %q", env)
		}
		used[auth.Key(s)] = true
		return s, nil
	}
	admin, err := secret(cfg.AdminEnv, 32)
	if err != nil {
		return nil, err
	}
	g := &Gateway{
		control: control{db: db, used: used},
		clients: map[string]http.Handler{}, reverse: map[auth.Digest]reverseRunner{},
		admin: auth.Key(admin), keys: map[auth.Digest]*accessKey{},
		backends: backend.NewRegistry(), history: telemetry.NewHistory(telemetry.DefaultHistoryCapacity),
	}
	var seats []scheduler.Seat
	var workers []scheduler.Worker
	owners := map[string]bool{}
	for _, s := range cfg.Seats {
		if !identifier.MatchString(s.ID) || owners[s.ID] || s.Capacity < 1 {
			return nil, errors.New("invalid seat identity or capacity")
		}
		if s.KeyEnv != "" {
			token, err := secret(s.KeyEnv, 32)
			if err != nil {
				return nil, err
			}
			g.keys[auth.Key(token)] = newAccessKey(keyInfo{Seat: s.ID})
		}
		seats = append(seats, scheduler.Seat{ID: s.ID, Capacity: s.Capacity})
		owners[s.ID] = true
	}
	// v0.3 workers were exclusively Codex HTTP runners.
	for _, w := range cfg.Workers {
		if w.Models != nil || (w.Provider != "" && w.Provider != "codex") || account.Mode("codex", w.AuthMode) != account.Subscription {
			return nil, errors.New("legacy workers require Codex subscriptions")
		}
		cfg.Backends = append(cfg.Backends, BackendConfig{ID: w.ID, Seat: w.Seat, Model: w.Model, Kind: scheduler.Runner, Provider: "codex", Protocol: backend.Responses, Connection: "http", URL: w.URL, SecretEnv: w.SecretEnv})
	}
	for _, b := range cfg.Backends {
		if !identifier.MatchString(b.ID) || !identifier.MatchString(b.Provider) || !owners[b.Seat] {
			return nil, errors.New("invalid backend ID, provider, model or seat binding")
		}
		minimum := 32
		if b.Kind == scheduler.API {
			minimum = 1
		} // vendor determines upstream credential format
		token, err := secret(b.SecretEnv, minimum)
		if err != nil {
			return nil, err
		}
		spec, err := g.register(binding{BackendConfig: b, Secret: token})
		if err != nil {
			return nil, fmt.Errorf("backend %s: %w", b.ID, err)
		}
		workers = append(workers, spec)
	}
	g.pool = scheduler.New(seats, workers, cfg.QueueLimit, time.Duration(cfg.WaitSeconds)*time.Second)
	if err := g.restore(data, owners); err != nil {
		return nil, err
	}
	if db != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		rows, err := db.ReadRequests(ctx)
		if err != nil {
			return nil, errors.New("cannot restore request history")
		}
		for _, rec := range rows {
			g.history.Add(rec)
		}
	}
	return g, nil
}

func (g *Gateway) register(entry binding) (scheduler.Worker, error) {
	b, token := entry.BackendConfig, entry.Secret
	spec := scheduler.Worker{ClaudeSDK: b.ClaudeSDK, AntigravityMCP: b.AntigravityMCP, ID: b.ID, Seat: b.Seat, Model: b.Model, Kind: b.Kind, Provider: b.Provider, Protocol: b.Protocol, Connection: b.Connection, Pending: b.Pending}
	if b.AntigravityMCP && b.Kind != scheduler.Runner {
		return spec, errors.New("Antigravity MCP requires a Runner")
	}
	if b.ClaudeSDK && (b.SecretEnv == "" || b.Kind != scheduler.Runner) {
		return spec, errors.New("Claude SDK requires a statically configured Runner")
	}
	route := backend.Route{AntigravityMCP: b.AntigravityMCP, ClaudeSDK: b.ClaudeSDK, Kind: b.Kind, Protocol: b.Protocol, Provider: b.Provider, UpstreamModel: b.Model}
	var ep backend.Endpoint
	switch b.Kind {
	case scheduler.API:
		if b.Provider == "antigravity" {
			return spec, errors.New("Antigravity requires a subscription runner")
		}
		if b.AuthMode != "" && b.AuthMode != account.APIKey {
			return spec, errors.New("direct API requires api_key")
		}
		spec.AuthMode, route.AuthMode = account.APIKey, account.APIKey
		if b.URL != "" || (b.Connection != "" && b.Connection != "direct") || b.Capacity < 1 || b.Capacity > 65536 || b.RPM < 0 || b.RPM > 10000000 {
			return spec, errors.New("invalid direct API connection, capacity or rpm")
		}
		if b.Protocol != backend.Responses && b.Protocol != backend.Chat && b.Protocol != backend.Anthropic && b.Protocol != backend.Gemini {
			return spec, errors.New("unsupported API protocol")
		}
		spec.Connection, spec.Capacity, spec.RPM = "direct", b.Capacity, b.RPM
		if len(b.Models) > 0 && (b.Model != "" || b.UpstreamModel != "") {
			return spec, errors.New("use either model or models")
		}
		direct, err := backend.DirectClient(b.BaseURL, token, b.Protocol)
		if err != nil {
			return spec, err
		}
		targets := make(map[string]backend.Target)
		for _, mapping := range b.mappings() {
			model := mapping.Model
			if !identifier.MatchString(model) || targets[model].Execute != nil {
				return spec, errors.New("invalid or duplicate public model")
			}
			upstream := mapping.UpstreamModel
			if upstream == "" {
				upstream = model
			}
			if len(upstream) > 256 || strings.ContainsAny(upstream, " \r\n\t") || (b.Protocol == backend.Gemini && (!identifier.MatchString(upstream) || strings.Contains(upstream, ".."))) {
				return spec, errors.New("invalid upstream model")
			}
			route.UpstreamModel = upstream
			targets[model] = backend.Target{Route: route, Endpoint: direct(upstream)}
			spec.Models = append(spec.Models, model)
		}
		spec.Model = spec.Models[0]
		return spec, g.backends.RegisterModels(b.ID, b.Seat, targets, entry.Version != 0 && b.Pending)
	case scheduler.Runner:
		if b.BaseURL != "" || b.UpstreamModel != "" || b.RPM != 0 || b.Capacity < 0 || b.Capacity > 1 {
			return spec, errors.New("unexpected API fields on a runner")
		}
		spec.AuthMode = account.Mode(b.Provider, b.AuthMode)
		spec.RunnerRevision = entry.RunnerRevision
		route.AuthMode = spec.AuthMode
		if spec.AuthMode == "" {
			return spec, errors.New("unsupported CLI provider or authentication mode")
		}
		if b.Protocol != backend.Responses {
			return spec, errors.New("unsupported runner protocol")
		}
		id := worker.Identity{AntigravityMCP: b.AntigravityMCP, ClaudeSDK: b.ClaudeSDK, AuthMode: spec.AuthMode, Provider: b.Provider, ID: b.ID, Seat: b.Seat, Model: b.Model}
		if b.Models != nil {
			id.Models = make([]string, len(b.Models))
			for i, mapping := range b.Models {
				if mapping.UpstreamModel != "" {
					return spec, errors.New("runner models cannot be remapped")
				}
				id.Models[i] = mapping.Model
			}
		}
		identity, err := id.Canonical()
		if err != nil {
			return spec, err
		}
		spec.Model, spec.Models = id.ModelIDs()[0], id.Models
		c := worker.Client{Identity: identity, Secret: token, URL: b.URL}
		switch b.Connection {
		case "http":
			u, err := url.Parse(b.URL)
			if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || strings.ContainsAny(b.URL, "?#") || strings.Trim(u.Path, "/") != "" {
				return spec, errors.New("runner URL must be an HTTP(S) origin")
			}
			ep = backend.Runner(c)
		case "reverse":
			if b.URL != "" {
				return spec, errors.New("reverse runner cannot have an inbound URL")
			}
			link := new(tunnel.Link)
			c.URL, c.Transport = "https://runner.invalid", link
			ep = backend.Runner(c)
			lifetime, retire := context.WithCancel(context.Background())
			g.reverse[auth.Key(token)] = reverseRunner{lifetime: lifetime, retire: retire, id: b.ID, link: link, probe: func(ctx context.Context, transport http.RoundTripper) (*account.Snapshot, bool) {
				pinned := c
				pinned.Transport = transport
				return pinned.Probe(ctx)
			}}
			ep.Probe = nil // The reverse connection owns its health lifecycle.
		default:
			return spec, errors.New("expected http or reverse runner connection")
		}
	default:
		return spec, errors.New("unknown backend kind")
	}
	// Every authorized route points at the same transport and scheduler slot.
	targets := make(map[string]backend.Target)
	for _, mapping := range b.mappings() {
		route.UpstreamModel = mapping.Model
		targets[mapping.Model] = backend.Target{Route: route, Endpoint: ep}
	}
	return spec, g.backends.RegisterModels(b.ID, b.Seat, targets, false)
}

func (b BackendConfig) mappings() []ModelMapping {
	if len(b.Models) > 0 {
		return b.Models
	}
	return []ModelMapping{{Model: b.Model, UpstreamModel: b.UpstreamModel}}
}
