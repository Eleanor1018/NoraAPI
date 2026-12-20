package gateway

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/auth"
	"github.com/Eleanor1018/NoraAPI/internal/backend"
	"github.com/Eleanor1018/NoraAPI/internal/scheduler"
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
	Workers []struct {
		worker.Identity
		URL       string `json:"url"`
		SecretEnv string `json:"secret_env"`
	} `json:"workers"`
}

type Gateway struct {
	admin    auth.Digest
	keys     map[auth.Digest]string
	backends *backend.Registry
	pool     *scheduler.Pool
}

var identifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

func Load(r io.Reader) (*Gateway, error) {
	var cfg Config
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if dec.Decode(&cfg) != nil || dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("invalid gateway JSON configuration")
	}
	if len(cfg.Seats) == 0 || len(cfg.Workers) == 0 || cfg.QueueLimit < 0 || cfg.QueueLimit > 4096 || cfg.WaitSeconds < 1 || cfg.WaitSeconds > 120 {
		return nil, errors.New("configure seats, workers, queue_limit (0..4096) and wait_seconds (1..120)")
	}
	used := map[auth.Digest]bool{}
	secret := func(env string) (string, error) {
		s := os.Getenv(env)
		if len(s) < 32 || strings.ContainsAny(s, " \r\n\t") || used[auth.Key(s)] {
			return "", fmt.Errorf("missing, short or reused secret in %q", env)
		}
		used[auth.Key(s)] = true
		return s, nil
	}
	admin, err := secret(cfg.AdminEnv)
	if err != nil {
		return nil, err
	}
	g := &Gateway{admin: auth.Key(admin), keys: map[auth.Digest]string{}, backends: backend.NewRegistry()}
	var seats []scheduler.Seat
	var workers []scheduler.Worker
	owners := map[string]bool{}
	for _, s := range cfg.Seats {
		if !identifier.MatchString(s.ID) || owners[s.ID] || s.Capacity < 1 {
			return nil, errors.New("invalid seat identity or capacity")
		}
		token, err := secret(s.KeyEnv)
		if err != nil {
			return nil, err
		}
		g.keys[auth.Key(token)] = s.ID
		seats = append(seats, scheduler.Seat{ID: s.ID, Capacity: s.Capacity})
		owners[s.ID] = true
	}
	for _, w := range cfg.Workers {
		u, err := url.Parse(w.URL)
		if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "" {
			return nil, errors.New("worker URL must be an HTTP(S) origin")
		}
		if !identifier.MatchString(w.ID) || !identifier.MatchString(w.Model) || !owners[w.Seat] {
			return nil, errors.New("invalid worker ID, model or seat binding")
		}
		token, err := secret(w.SecretEnv)
		if err != nil {
			return nil, err
		}
		ep := backend.Runner(worker.Client{Identity: w.Identity, Secret: token, URL: w.URL})
		route := backend.Route{Kind: scheduler.Runner, Protocol: backend.Responses, Provider: "codex", UpstreamModel: w.Model}
		if err := g.backends.Register(w.ID, w.Seat, w.Model, route, ep); err != nil {
			return nil, err
		}
		workers = append(workers, scheduler.Worker{ID: w.ID, Kind: route.Kind, Connection: "http", Protocol: route.Protocol, Provider: route.Provider, Model: w.Model, Seat: w.Seat})
	}
	g.pool = scheduler.New(seats, workers, cfg.QueueLimit, time.Duration(cfg.WaitSeconds)*time.Second)
	return g, nil
}
