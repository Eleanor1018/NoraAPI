package scheduler

import (
	"crypto/sha256"
	"slices"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// This is an ownership fence, separate from best-effort affinity. Keep only
// the scoped call digest and registration, never arguments, output or history.
type callKey struct {
	thread
	id [sha256.Size]byte
}

// Fold ordered IDs into one bounded key. An omitted, substituted or reordered
// earlier call cannot redirect the latest result. The original Runner checks
// the contents of each pair independently against its checkpoint.
func appendCall(prefix [sha256.Size]byte, id string) [sha256.Size]byte {
	h := sha256.New()
	h.Write(prefix[:])
	h.Write([]byte(id))
	return [sha256.Size]byte(h.Sum(nil))
}

const handoffLifetime = 15 * time.Second

type handoff struct {
	binding
	expires time.Time
	used    bool
}

func (h *handoff) valid(now time.Time) bool {
	return !h.used && now.Before(h.expires)
}

// Resolve after thread serialization. A result can arrive before the
// preceding stream releases its lease and publishes its call.
func (p *Pool) pin(t *ticket, workers []*Worker) []*Worker {
	h, ok := p.handoffs.Peek(*t.reply)
	now := time.Now()
	if t.require == 0 && t.owner == nil && (!ok || !now.Before(h.expires)) {
		// Stateless Codex accepts client histories without a live call.
		return workers
	}
	if !ok || !h.valid(now) || (t.owner != nil && t.owner != h) {
		t.err, t.rejection = turn.ErrInvalid, "invalid_request"
		return nil
	}
	if h.worker.registered != h.registration || !slices.Contains(workers, h.worker) || !h.worker.supports(t.require) {
		t.err, t.rejection = turn.ErrModel, "model_unavailable"
		return nil
	}
	t.owner = h
	t.candidates = 1
	return []*Worker{h.worker}
}

func (p *Pool) observeCall(t *ticket, id [sha256.Size]byte, delivered bool) {
	key := callKey{t.thread, id}
	now := time.Now()
	h := &handoff{binding: binding{t.worker, t.registration}, expires: now.Add(handoffLifetime)}
	if t.require != 0 {
		// The Runner may be waiting even if the client disconnected
		// before the final frame. Reserve capacity but do not grant a reply.
		t.worker.waitingUntil = h.expires
	}
	if !delivered {
		return
	}
	if old, ok := p.handoffs.Peek(key); ok && now.Before(old.expires) && old.binding != h.binding {
		// Two instances emitted the same ID for the same conversation.
		// An ambiguous reply must never be delivered to either one.
		h.used = true
	}
	p.handoffs.Add(key, h)
}
