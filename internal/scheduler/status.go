package scheduler

import (
	"cmp"
	"slices"
	"time"
)

type Status struct {
	Pending    []Worker `json:"pending"`
	Workers    []Worker `json:"workers"`
	Seats      []Seat   `json:"seats"`
	Queued     int      `json:"queued"`
	QueueLimit int      `json:"queue_limit"`
	Completed  uint64   `json:"completed"`
	Failed     uint64   `json:"failed"`
	Uptime     int64    `json:"uptime_seconds"`
}

func (p *Pool) Status() Status {
	p.mu.Lock()
	s := Status{Workers: []Worker{}, Pending: []Worker{}, Queued: len(p.queue), QueueLimit: p.limit, Uptime: int64(time.Since(p.start).Seconds())}
	now := time.Now()
	for _, w := range p.workers {
		s.Completed += w.Completed
		s.Failed += w.Failed
		if w.Pending {
			s.Pending = append(s.Pending, *w)
			continue
		}
		snapshot := *w
		if now.Before(w.unavailableUntil) || now.Before(w.limitedUntil) {
			snapshot.Healthy = false
		}
		s.Workers = append(s.Workers, snapshot)
	}
	for _, seat := range p.seats {
		s.Seats = append(s.Seats, *seat)
	}
	p.mu.Unlock()
	slices.SortFunc(s.Pending, func(a, b Worker) int { return cmp.Compare(a.ID, b.ID) })
	slices.SortFunc(s.Workers, func(a, b Worker) int { return cmp.Compare(a.ID, b.ID) })
	slices.SortFunc(s.Seats, func(a, b Seat) int { return cmp.Compare(a.ID, b.ID) })
	return s
}
