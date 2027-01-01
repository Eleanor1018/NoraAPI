// Package scheduler leases capacity on authorized backends.
// Admission, reservation and cancellation share one lock. No I/O holds it.
package scheduler

import (
	"context"
	"crypto/sha256"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"github.com/hashicorp/golang-lru/v2/simplelru"
	"golang.org/x/time/rate"
)

type Seat struct {
	Managed         bool `json:"managed,omitempty"`
	round           uint64
	lastProject     string
	PausedProviders []string `json:"paused_providers,omitempty"`
	ID              string   `json:"id"`
	Capacity        int      `json:"capacity"`
	Active          int      `json:"active"`
	Paused          bool     `json:"paused"`
}

const (
	Runner = "runner"
	API    = "api"
)

type Worker struct {
	ClaudeSDK        bool                  `json:"claude_sdk,omitempty"`
	AntigravityMCP   bool                  `json:"antigravity_mcp,omitempty"`
	ModelChecks      map[string]ModelCheck `json:"model_checks,omitzero"`
	RunnerRevision   uint64                `json:"runner_revision,omitempty"`
	Scheduling       Policy                `json:"scheduling"`
	Models           []string              `json:"models,omitempty"` // All public names sharing one backend. Model remains the first for older clients.
	Version          uint64                `json:"-"`
	AuthMode         string                `json:"auth_mode"`
	Online           bool                  `json:"online,omitempty"` // Authenticated Runner transport, independent of readiness.
	Account          *account.Snapshot     `json:"account,omitempty"`
	registered       uint64                // Inventory revision when this binding was installed.
	published        uint64                // Start of the current uninterrupted publication.
	replaced         bool                  // Same ID, different binding. Older tickets cannot use it.
	reserved         int                   // Uncharged RPM slots awaiting the final authorization check.
	testing          bool
	consecutive      int
	waitingUntil     time.Time // A suspended CLI accepts only its own tool result.
	unavailableUntil time.Time
	limitedUntil     time.Time
	Pending          bool       `json:"-"`
	RPM              int        `json:"rpm"`
	Kind             string     `json:"kind"`
	Protocol         string     `json:"protocol"`
	Connection       string     `json:"connection"`
	Capacity         int        `json:"capacity"`
	Active           int        `json:"active"`
	ID               string     `json:"id"`
	Provider         string     `json:"provider"`
	Model            string     `json:"model"`
	Seat             string     `json:"seat"`
	Healthy          bool       `json:"healthy"`
	Draining         bool       `json:"draining"`
	Busy             bool       `json:"busy"`
	Completed        uint64     `json:"completed"`
	Failed           uint64     `json:"failed"`
	LastSeen         *time.Time `json:"last_seen"`
}

type route struct{ seat, model string }
type thread struct {
	route
	session string
}

// Routing is supplied by the gateway after authorization. Only Thread
// serializes requests. Affinity never grants access or blocks an idle peer.
type Routing struct {
	// ResultID is supplied by the client. CallID receives the ID actually
	// emitted by the Runner during this synchronous dispatch.
	ResultID             string
	PriorCalls           []string // Earlier calls from this same native job, in order.
	CallID               *string
	Require              Capability
	Workload             Workload
	Seat, Model, Project string
	Thread, Affinity     string
}

type ticket struct {
	reply    *callKey
	owner    *handoff
	require  Capability
	workload Workload
	thread
	retired         []string // Only populated on retirement while queued.
	round           uint64
	project         string
	sticky          thread
	ready           chan struct{}
	candidates      int
	affinity        bool
	selection, miss string
	registration    uint64
	rejection       string
	worker          *Worker
	budget          *rate.Limiter
	version         uint64
	cutoff          uint64
	err             error
}

type Pool struct {
	revision uint64
	mu       sync.Mutex
	start    time.Time
	limit    int
	wait     time.Duration
	seats    map[string]*Seat
	workers  map[string]*Worker
	routes   map[route][]*Worker
	active   map[thread]bool
	affinity *simplelru.LRU[thread, binding]
	handoffs *simplelru.LRU[callKey, *handoff]
	latency  *simplelru.LRU[series, *recent]
	credits  map[route]map[*Worker]int64
	queue    []*ticket
	rates    map[string]*rate.Limiter
}

// New accepts a validated inventory. Runners need a probe. Direct APIs are eligible without a billable probe.
func New(seats []Seat, workers []Worker, limit int, wait time.Duration) *Pool {
	cache, _ := simplelru.NewLRU[thread, binding](16384, nil)
	handoffs, _ := simplelru.NewLRU[callKey, *handoff](16384, nil)
	latency, _ := simplelru.NewLRU[series, *recent](4096, nil)
	p := &Pool{handoffs: handoffs, latency: latency, start: time.Now(), limit: limit, wait: wait, seats: map[string]*Seat{},
		workers: map[string]*Worker{}, rates: map[string]*rate.Limiter{}, routes: map[route][]*Worker{}, active: map[thread]bool{}, affinity: cache, credits: map[route]map[*Worker]int64{}}
	p.Extend(seats, workers)
	return p
}

// Extend adds validated, unique bindings to the live pool without replacing
// leases, cooldowns, thread affinity or callers waiting on a route.
func (p *Pool) Extend(seats []Seat, workers []Worker) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, s := range seats {
		p.seats[s.ID] = &Seat{ID: s.ID, Capacity: s.Capacity, Managed: s.Managed}
	}
	for _, spec := range workers {
		w := Worker{Scheduling: Policy{Weight: 1}, Pending: spec.Pending, ID: spec.ID, Seat: spec.Seat, Provider: spec.Provider, Model: spec.Model,
			Kind: spec.Kind, Protocol: spec.Protocol, Connection: spec.Connection, Capacity: 1}
		if w.Kind == API {
			w.AuthMode = account.APIKey
			w.Healthy = true
			p.configureAPI(&w, spec)
		} else {
			w.Kind = Runner
			w.ClaudeSDK, w.AntigravityMCP = spec.ClaudeSDK, spec.AntigravityMCP
			w.RunnerRevision = spec.RunnerRevision
			w.Models = slices.Clone(spec.Models)
			if w.Provider == "" {
				w.Provider = "codex"
			}
			w.AuthMode = account.Mode(w.Provider, spec.AuthMode)
			if w.AuthMode == account.Subscription {
				w.ModelChecks = make(map[string]ModelCheck)
			}
		}
		p.workers[w.ID] = &w
		if !w.Pending {
			p.addRoute(&w)
		}
	}
	p.dispatch()
}

// Run never retries an admitted request, including after a partial stream.
func (p *Pool) Run(ctx context.Context, seat, model, session string, run func(workerID string) error) (err error) {
	var record telemetry.Record
	return p.RunObserved(ctx, seat, model, session, &record, func(id string) error {
		if err := run(id); err != nil {
			return err
		}
		record.Outcome = telemetry.Completed
		return nil
	})
}

// RunObserved records the admission decision after ownership of the ticket has
// returned to this goroutine. A nil record leases capacity for a non-generation
// operation. The callback sets the model outcome before releasing its lease.
func (p *Pool) RunObserved(ctx context.Context, seat, model, session string, record *telemetry.Record, run func(string) error) error {
	return p.RunChecked(ctx, seat, model, session, record, nil, run)
}

// RunChecked validates a lease outside the pool lock. A rejected ticket
// returns its channel budget without changing upstream health.
func (p *Pool) RunChecked(ctx context.Context, seat, model, session string, record *telemetry.Record, check, run func(string) error) (err error) {
	return p.Schedule(ctx, Routing{Seat: seat, Model: model, Thread: session, Affinity: session}, record, check, run)
}

func (p *Pool) Schedule(ctx context.Context, r Routing, record *telemetry.Record, check, run func(string) error) (err error) {
	start := time.Now()
	key := route{r.Seat, r.Model}
	t := &ticket{thread: thread{key, r.Thread}, sticky: thread{key, r.Affinity}, project: r.Project, workload: r.Workload, require: r.Require}
	if r.ResultID != "" && t.session != "" {
		var history [sha256.Size]byte
		for _, id := range r.PriorCalls {
			history = appendCall(history, id)
		}
		t.reply = &callKey{t.thread, appendCall(history, r.ResultID)}
	}
	err = p.acquire(ctx, t)
	if record != nil {
		record.QueueMS = time.Since(start).Milliseconds()
		record.Candidates = t.candidates
		record.Reason = t.rejection
		if err == nil {
			record.Backend = t.worker.ID
			record.Affinity = t.affinity
			record.Selection, record.AffinityMiss = t.selection, t.miss
		}
	}
	if err != nil {
		return err
	}
	var started time.Time
	finished := false
	defer func() {
		observed := t.session != "" && r.CallID != nil && *r.CallID != ""
		delivered := observed && finished && err == nil && ctx.Err() == nil
		var id [sha256.Size]byte
		if delivered {
			if t.require == AntigravityMCP && t.reply != nil {
				id = t.reply.id
			}
			id = appendCall(id, *r.CallID)
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		w := t.worker
		successful := finished && err == nil
		dispatched := !started.IsZero() && !errors.Is(err, turn.ErrLocalInvalid)
		if record != nil && !dispatched {
			record.Backend, record.Affinity = "", false
			record.Selection, record.AffinityMiss = "", ""
		}
		if record != nil && record.Backend != "" {
			successful = finished && record.Outcome == telemetry.Completed
			if successful {
				w.Completed++
				if err == nil && ctx.Err() == nil {
					p.observeFirst(t, record, started)
				}
			} else {
				w.Failed++
			}
		}
		// A clean transport carrying a model error is neutral for endpoint health.
		if w.Kind == API && t.version == w.Version && finished && ctx.Err() == nil && (err != nil || successful) {
			w.recordAPI(err, time.Now().UTC())
		}
		if dispatched && w.ModelChecks != nil {
			w.observeDenial(p.seats[r.Seat], r.Model, err)
		}
		// A native Runner rejects an invalid checkpoint before delivering
		// the result. Keep its original deadline and reservation. A lost
		// transport is ambiguous and must still consume the handoff.
		rejected := t.require != 0 && err == turn.ErrInvalid
		if dispatched && t.owner != nil && !rejected {
			if t.require == 0 && (!successful || err != nil || ctx.Err() != nil) {
				// A fresh Codex request can rebuild from its full input.
				// Never retry the failed request here.
				p.handoffs.Remove(*t.reply)
			} else {
				t.owner.used = true
				w.waitingUntil = time.Time{}
			}
		}
		if observed {
			p.observeCall(t, id, successful && delivered)
		}
		// Reservations serialize turns, but only dispatch establishes affinity.
		if dispatched && t.sticky.session != "" {
			p.affinity.Add(t.sticky, binding{w, t.registration})
		}
		// Only an independent probe changes health. A rejected turn or
		// disconnected client is not evidence that the runner is offline.
		p.release(t)
		p.dispatch()
	}()
	if err = ctx.Err(); err != nil {
		return err
	}
	if check != nil {
		if err = check(t.worker.ID); err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
	}
	if reason, rejected := p.commitLease(t); rejected != nil {
		if record != nil {
			record.Reason = reason
		}
		return rejected
	}
	started = time.Now()
	err = run(t.worker.ID)
	finished = true
	return err
}

func (p *Pool) acquire(ctx context.Context, t *ticket) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p.mu.Lock()
	if p.try(t, false) {
		p.mu.Unlock()
		return t.err
	}
	if !p.enqueue(t) {
		t.rejection = "queue_full"
		p.mu.Unlock()
		return turn.ErrBusy
	}
	p.mu.Unlock()
	timeout := time.NewTimer(p.wait)
	defer timeout.Stop()
	select {
	case <-t.ready:
		return t.err
	case <-ctx.Done():
	case <-timeout.C:
	}
	// A concurrent release may already have granted this ticket.
	p.mu.Lock()
	defer p.mu.Unlock()
	if ctx.Err() == nil && (t.worker != nil || t.err != nil) {
		return t.err
	}
	if t.worker != nil {
		p.release(t)
		p.dispatch()
	} else if i := slices.Index(p.queue, t); i >= 0 {
		p.cancelQueued(i)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	t.rejection = "queue_timeout"
	return turn.ErrBusy
}

// The authorization callback runs without the scheduler lock. A probe,
// another request or an operator may have withdrawn the grant meanwhile.
// Check it again and spend any reserved RPM token in the same critical section.
func (p *Pool) commitLease(t *ticket) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	w := t.worker
	if w.registered != t.registration || w.Pending || !w.supports(t.require) {
		return "model_unavailable", turn.ErrModel
	}
	if t.owner != nil && !t.owner.valid(time.Now()) {
		return "invalid_request", turn.ErrInvalid
	}
	if w.AuthMode == account.Subscription && slices.Contains(p.seats[t.seat].PausedProviders, w.Provider) {
		return "seat_paused", turn.ErrBusy
	}
	switch w.readiness(t.model, time.Now()) {
	case "draining":
		return "model_unavailable", turn.ErrModel
	case "blocked":
		return "account_unavailable", turn.ErrUnavailable
	case "offline":
		return "no_healthy_backend", turn.ErrUnavailable
	case "limited":
		return "rate_limited", turn.ErrBusy
	}
	if t.budget == nil {
		return "", nil
	}
	if !t.budget.Allow() {
		return "rate_limited", turn.ErrBusy
	}
	w.reserved--
	t.budget = nil
	// With spare concurrency a waiter may be blocked only by our hold.
	// Report a spent token now, without waiting for the stream to end.
	if !w.Busy && len(p.queue) > 0 {
		p.dispatch()
	}
	return "", nil
}

func (p *Pool) release(t *ticket) {
	if t.budget != nil {
		t.worker.reserved--
	}
	t.worker.Active--
	t.worker.Busy = t.worker.Active >= t.worker.Capacity
	p.seats[t.seat].Active--
	delete(p.active, t.thread)
}

// A new replica can help an existing route. An operator changing or
// reusing an old ID must never transfer its queued work to new credentials.
func (t *ticket) rebound(w *Worker) bool {
	return (w.replaced && w.registered > t.cutoff) || slices.Contains(t.retired, w.ID)
}

// try returns false only when waiting for capacity can help.
func (p *Pool) try(t *ticket, queued bool) bool {
	workers := p.routes[t.route]
	t.candidates = len(workers)
	// New replicas can share an existing route, but an edit cannot transfer
	// a ticket to another credential. Reject a withdrawn route even while
	// a stream from the same session is still running.
	changed := queued && t.cutoff != p.revision
	if changed || t.require != 0 {
		retained := !changed
		for _, w := range workers {
			if !w.supports(t.require) {
				t.candidates--
			} else if !changed || w.published <= t.cutoff {
				retained = true
			} else if t.rebound(w) {
				t.candidates--
			}
		}
		if !retained {
			t.candidates = 0
		}
	}
	if t.candidates == 0 {
		t.rejection = "model_unavailable"
		t.err = turn.ErrModel
		return true
	}
	s := p.seats[t.seat]
	if workers[0].AuthMode == account.Subscription && slices.Contains(s.PausedProviders, workers[0].Provider) {
		t.rejection = "seat_paused"
		t.err = turn.ErrBusy
		return true
	}
	if p.active[t.thread] {
		return false
	}
	if t.reply != nil {
		workers = p.pin(t, workers)
		if t.err != nil {
			return true
		}
	}
	prior, _ := p.affinity.Peek(t.sticky)
	t.miss = ""
	if prior.worker != nil {
		t.miss = "changed"
	}
	var local [8]*Worker
	peers := local[:0]
	var second *Worker
	available, throttled, saturated := false, false, false
	reconnecting, blocked, waiting := false, false, false
	now := time.Now()
	for _, w := range workers {
		if changed && t.rebound(w) {
			continue
		}
		preferred := w == prior.worker && w.registered == prior.registration
		if !w.supports(t.require) {
			if preferred {
				t.miss = "capability"
			}
			continue
		}
		skip := p.unavailable(w, t.model, now)
		if skip == "" && t.owner == nil && now.Before(w.waitingUntil) {
			// No active lease will wake waiters at CLI tool expiry. Let an
			// unrelated turn use an idle peer or report backpressure now.
			waiting = true
			if preferred {
				t.miss = "busy"
			}
			continue
		}
		switch skip {
		case "offline":
			reconnecting = reconnecting || w.Kind == Runner
		case "blocked":
			blocked = true
		case "busy":
			saturated = true
		case "limited":
			throttled = true
		case "":
			available = true
		}
		if skip != "" {
			if preferred {
				t.miss = skip
			}
			continue
		}
		if preferred {
			peers = append(peers[:0], w)
			t.miss = ""
			break
		}
		if len(peers) > 0 {
			order, _ := compareRank(w, peers[0], now)
			if order < 0 {
				if second == nil {
					second = w
				} else if order, _ := compareRank(w, second, now); order > 0 {
					second = w
				}
				continue
			}
			if order > 0 {
				second = peers[0]
				peers = peers[:0]
			}
		}
		peers = append(peers, w)
	}
	if !available && !saturated && waiting {
		t.rejection, t.err = "upstream_busy", turn.ErrBusy
		return true
	}
	if !available && !saturated && !throttled {
		// A brief probe failure must not flush an existing queue. Its
		// original timeout remains in force and no execution is replayed.
		if queued && reconnecting {
			return false
		}
		t.rejection = "no_healthy_backend"
		if blocked && !reconnecting {
			t.rejection = "account_unavailable"
		}
		t.err = turn.ErrUnavailable
		return true
	}
	// A refill alone cannot wake the capacity queue. Signal backpressure now.
	if len(peers) == 0 && throttled && !saturated {
		t.rejection = "rate_limited"
		t.err = turn.ErrBusy
		return true
	}
	if len(peers) == 0 || s.Active >= s.Capacity {
		return false
	}
	best, reason := p.fastest(t, peers, now), "latency"
	if best == nil {
		best, reason = p.pick(t.route, peers)
	}
	t.affinity = best == prior.worker && best.registered == prior.registration
	if t.owner != nil {
		reason, t.miss = "handoff", ""
	} else if t.affinity {
		reason = "affinity"
	} else if len(peers) == 1 && second != nil {
		_, reason = compareRank(best, second, now)
	}
	t.selection = reason
	t.registration = best.registered
	if t.budget = p.rates[best.ID]; t.budget != nil {
		best.reserved++
	}
	t.worker, t.version = best, best.Version

	s.lastProject = t.project
	s.round = max(s.round, t.round)
	best.Active++
	best.Busy = best.Active == best.Capacity
	s.Active++
	if t.session != "" {
		p.active[t.thread] = true
	}
	return true
}

// Direct providers have no common free health endpoint. Cool down only
// the failing binding. A prior in-flight success cannot cancel a 429.
func (w *Worker) recordAPI(err error, now time.Time) {
	var limit *turn.RateLimit
	switch {
	case err == nil:
		w.LastSeen = &now
		w.consecutive = 0
	case errors.As(err, &limit):
		if until := now.Add(limit.After); until.After(w.limitedUntil) {
			w.limitedUntil = until
		}
	case errors.Is(err, turn.ErrUnavailable):
		w.consecutive++
		if w.consecutive >= 3 {
			w.unavailableUntil = now.Add(30 * time.Second)
			w.consecutive = 0
		}
	}
}

// Assign each project its next slot in the seat's virtual service rounds.
// The project just awarded capacity joins one round later. Within a round
// insertion is stable. No per-project state survives when the queue drains.
func (p *Pool) enqueue(t *ticket) bool {
	if len(p.queue) >= p.limit {
		return false
	}
	seat := p.seats[t.seat]
	t.round = seat.round + 1
	if seat.lastProject == t.project {
		t.round++
	}
	perSeat := (p.limit + len(p.seats) - 1) / len(p.seats)
	count := 0
	for _, q := range p.queue {
		if q.seat != t.seat {
			continue
		}
		count++
		if count >= perSeat {
			return false
		}
		if q.project == t.project {
			t.round = max(t.round, q.round+1)
		}
	}
	t.ready = make(chan struct{})
	t.cutoff = p.revision
	i := slices.IndexFunc(p.queue, func(q *ticket) bool { return q.seat == t.seat && q.round > t.round })
	if i < 0 {
		i = len(p.queue)
	}
	p.queue = slices.Insert(p.queue, i, t)
	return true
}

// A cancelled ticket gives its service slot to the next ticket in the
// same project. Preserve each request's deadline and publication cutoff.
func (p *Pool) cancelQueued(i int) {
	gone := p.queue[i]
	round := gone.round
	for j := i + 1; j < len(p.queue); j++ {
		q := p.queue[j]
		if q.seat == gone.seat && q.project == gone.project {
			q.round, round = round, q.round
			p.queue[i] = q
			i = j
		}
	}
	p.queue = slices.Delete(p.queue, i, i+1)
}

// Skip blocked tickets without letting one project stall another.
func (p *Pool) dispatch() {
	p.queue = slices.DeleteFunc(p.queue, func(t *ticket) bool {
		if !p.try(t, true) {
			return false
		}
		close(t.ready)
		return true
	})
}

func (p *Pool) Observe(id string, healthy bool) { p.ObserveRunner(id, nil, healthy) }

// Publish transport and account readiness together, before considering queued
// work. A successful heartbeat never resumes a paused seat or a drained worker.
func (p *Pool) ObserveRunner(id string, a *account.Snapshot, online bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	w := p.workers[id]
	if w == nil {
		return
	}
	if !online || w.AuthMode != account.Subscription || w.Kind != Runner {
		a = nil
	}
	transition := w.Online != online || w.Account.Blocked() != a.Blocked()
	if len(w.Models) > 1 && w.Kind == Runner && online {
		for _, model := range w.Models {
			if w.Account.CanDispatchModel(w.Provider, model) != a.CanDispatchModel(w.Provider, model) {
				transition = true
				break
			}
		}
	}
	w.Online, w.Account = online, a
	healthy := online && a.CanDispatch(w.Provider)
	// Only Codex has legacy subscription runners without account checks.
	if w.AuthMode == account.Subscription && (w.Provider != "codex" || len(w.Models) > 1) {
		healthy = healthy && a != nil && a.Login == account.Verified && a.ValidFor(w.models())
	}
	if online {
		now := time.Now().UTC()
		w.LastSeen = &now
	}
	if transition || w.Healthy != healthy {
		w.Healthy = healthy
		p.dispatch()
	}
}

func (p *Pool) Drain(id string, drain bool) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	w := p.workers[id]
	// A drained channel may be awaiting verification when restored.
	if w == nil || (w.Pending && w.Version == 0) {
		return false
	}
	w.Draining = drain
	p.dispatch()
	return true
}

// Replace the slice on changes. Published Status snapshots may still refer
// to the old slice after the pool lock is released.
func (s *Seat) setPaused(provider string, paused bool) {
	providers := s.PausedProviders
	if provider == "" && !paused {
		providers = nil
	} else if i, found := slices.BinarySearch(providers, provider); found != paused {
		if paused {
			providers = slices.Insert(slices.Clone(providers), i, provider)
		} else {
			providers = slices.Delete(slices.Clone(providers), i, i+1)
		}
	}
	s.PausedProviders = providers
	s.Paused = len(providers) > 0
}

func (p *Pool) SetPaused(id, provider string, paused bool) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.seats[id] == nil || (provider == "" && paused) {
		return false
	}
	p.seats[id].setPaused(provider, paused)
	p.dispatch()
	return true
}

func (p *Pool) addRoute(w *Worker) {
	// An existing draft can join a live route, but cannot keep that route
	// alive for tickets queued before its publication.
	p.revision++
	w.published = p.revision
	for _, model := range w.models() {
		r := route{w.Seat, model}
		p.routes[r] = append(p.routes[r], w)
	}
}

// Activate publishes a preauthorized binding, never a caller-provided URL.
func (p *Pool) Activate(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	w := p.workers[id]
	if w == nil || w.Version != 0 {
		return false
	}
	if w.Pending {
		w.Pending = false
		p.addRoute(w)
		p.dispatch()
	}
	return true
}

func (p *Pool) Enabled(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	w := p.workers[id]
	return w != nil && !w.Pending
}

func (p *Pool) Models(seat string) []string {
	p.mu.Lock()
	var models []string
	for r := range p.routes {
		if r.seat == seat {
			models = append(models, r.model)
		}
	}
	p.mu.Unlock()
	slices.Sort(models)
	return models
}

func (p *Pool) PausedProviders(seat string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if s := p.seats[seat]; s != nil {
		return slices.Clone(s.PausedProviders)
	}
	return nil
}

// SetCapacity applies a committed seat limit to future reservations. Existing
// leases may exceed the new limit temporarily and must finish normally.
func (p *Pool) SetCapacity(id string, capacity int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	seat := p.seats[id]
	if seat == nil || capacity < 1 || capacity > 65536 {
		return
	}
	previous := seat.Capacity
	seat.Capacity = capacity
	if capacity > previous {
		p.dispatch()
	}
}
