package auth

import (
	"crypto/rand"
	"slices"
	"sync"
	"time"
)

const (
	sessionTTL  = 8 * time.Hour
	maxSessions = 32
)

type session struct {
	key     Digest
	expires time.Time
}

// Sessions is a concurrency-safe, bounded per-process admin bearer session pool.
type Sessions struct {
	mu      sync.Mutex
	entries []session
}

func (s *Sessions) Issue() string {
	token := rand.Text() + rand.Text()
	key := Key(token)

	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	s.pruneLocked(now)
	if len(s.entries) == maxSessions {
		s.entries = slices.Delete(s.entries, 0, 1)
	}
	s.entries = append(s.entries, session{
		key:     key,
		expires: now.Add(sessionTTL),
	})
	return token
}

func (s *Sessions) Valid(key Digest) bool {
	if s == nil || key == (Digest{}) {
		return false
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.pruneLocked(time.Now())
	for _, e := range s.entries {
		if e.key == key {
			return true
		}
	}
	return false
}

func (s *Sessions) Revoke(key Digest) {
	if s == nil || key == (Digest{}) {
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.entries = slices.DeleteFunc(s.entries, func(e session) bool {
		return e.key == key
	})
}

func (s *Sessions) pruneLocked(now time.Time) {
	s.entries = slices.DeleteFunc(s.entries, func(e session) bool {
		return !now.Before(e.expires)
	})
}
