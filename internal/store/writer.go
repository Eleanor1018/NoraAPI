package store

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
)

// The inference path never takes the database lock. A full queue only loses
// persistence of the affected records, which remain visible in memory.
type requestWriter struct {
	mu      sync.Mutex
	pending chan telemetry.Record
	done    chan struct{}
	closed  bool
	dropped atomic.Uint64
}

func (s *Store) EnqueueRequest(r telemetry.Record) {
	if s == nil {
		return
	}
	w := &s.writer
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		w.dropped.Add(1)
		return
	}
	if w.pending == nil {
		w.pending = make(chan telemetry.Record, 512)
		w.done = make(chan struct{})
		go s.writeRequests()
	}
	select {
	case w.pending <- r:
	default:
		w.dropped.Add(1)
	}
}

func (s *Store) DroppedRequests() uint64 {
	if s == nil {
		return 0
	}
	return s.writer.dropped.Load()
}

func (w *requestWriter) close() {
	w.mu.Lock()
	if !w.closed && w.pending != nil {
		close(w.pending)
	}
	w.closed = true
	w.mu.Unlock()
	if w.done != nil {
		<-w.done
	}
}

func (s *Store) writeRequests() {
	w := &s.writer
	defer close(w.done)
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	batch := make([]telemetry.Record, 0, 64)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if s.AppendRequests(ctx, batch) != nil {
			w.dropped.Add(uint64(len(batch)))
		}
		clear(batch)
		batch = batch[:0]
	}
	for {
		select {
		case r, ok := <-w.pending:
			if !ok {
				flush()
				return
			}
			batch = append(batch, r)
			if len(batch) == cap(batch) {
				flush()
			}
		case <-ticker.C:
			flush()
		}
	}
}
