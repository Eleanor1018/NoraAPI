package telemetry

import "sync"

const DefaultHistoryCapacity = 4096

// History is a thread-safe bounded circular buffer of sanitized telemetry records.
type History struct {
	mu    sync.RWMutex
	buf   []Record
	next  int
	count int
}

// NewHistory returns a bounded in-memory History with the given capacity.
// Non-positive capacities default to DefaultHistoryCapacity (4096).
func NewHistory(capacity int) *History {
	if capacity <= 0 {
		capacity = DefaultHistoryCapacity
	}
	return &History{
		buf: make([]Record, capacity),
	}
}

// Add appends a record in O(1) time, evicting the oldest record when full.
func (h *History) Add(r Record) {
	if h == nil {
		return
	}
	r = cloneRecord(r)

	h.mu.Lock()
	if len(h.buf) > 0 {
		h.buf[h.next] = r
		h.next++
		if h.next == len(h.buf) {
			h.next = 0
		}
		if h.count < len(h.buf) {
			h.count++
		}
	}
	h.mu.Unlock()
}

// Query filters, paginates (newest inserted first), and summarizes matching records.
// Only a flat copy of the ring buffer occurs under the lock.
func (h *History) Query(f Filter) Page {
	if h == nil || (!f.Since.IsZero() && !f.Until.IsZero() && !f.Since.Before(f.Until)) {
		return emptyPage()
	}
	return queryRecords(h.snapshot(), f)
}

func (h *History) snapshot() []Record {
	h.mu.RLock()
	defer h.mu.RUnlock()

	if h.count == 0 || len(h.buf) == 0 {
		return nil
	}
	snap := make([]Record, h.count)
	if h.count < len(h.buf) {
		copy(snap, h.buf[:h.count])
		return snap
	}
	n := copy(snap, h.buf[h.next:])
	copy(snap[n:], h.buf[:h.next])
	return snap
}

func cloneRecord(r Record) Record {
	if r.RunnerPath != nil {
		path := *r.RunnerPath
		r.RunnerPath = &path
	}
	if r.FirstMS == nil && r.DispatchMS == nil && r.Usage.Empty() {
		return r
	}
	var vals [6]int64
	if r.DispatchMS != nil {
		vals[5] = *r.DispatchMS
		r.DispatchMS = &vals[5]
	}
	if r.FirstMS != nil {
		vals[0] = *r.FirstMS
		r.FirstMS = &vals[0]
	}
	if r.Usage.Input != nil {
		vals[1] = *r.Usage.Input
		r.Usage.Input = &vals[1]
	}
	if r.Usage.Output != nil {
		vals[2] = *r.Usage.Output
		r.Usage.Output = &vals[2]
	}
	if r.Usage.Total != nil {
		vals[3] = *r.Usage.Total
		r.Usage.Total = &vals[3]
	}
	if r.Usage.Cached != nil {
		vals[4] = *r.Usage.Cached
		r.Usage.Cached = &vals[4]
	}
	return r
}
