package auth

import (
	"crypto/rand"
	"sync"
	"testing"
	"time"
)

func TestSessionsIssueValidAndRevoke(t *testing.T) {
	s := NewSessions()

	if s.Valid(Digest{}) {
		t.Fatal("zero digest must not be valid")
	}
	if s.Valid(Key("unknown")) {
		t.Fatal("unknown token must not be valid")
	}
	s.Revoke(Digest{})
	s.Revoke(Key("unknown"))

	wantLen := 2 * len(rand.Text())
	t1 := s.Issue()
	t2 := s.Issue()
	if t1 == t2 {
		t.Fatal("issued tokens must be distinct")
	}
	for _, tok := range []string{t1, t2} {
		if len(tok) != wantLen {
			t.Fatalf("token length = %d, want %d", len(tok), wantLen)
		}
		for i := range len(tok) {
			c := tok[i]
			if !((c >= 'A' && c <= 'Z') || (c >= '2' && c <= '7')) {
				t.Fatalf("unexpected token byte %q in %q", c, tok)
			}
		}
	}

	k1, k2 := Key(t1), Key(t2)
	if !s.Valid(k1) || !s.Valid(k2) {
		t.Fatal("issued tokens must be valid")
	}
	if len(s.entries) != 2 || s.entries[0].key != k1 || s.entries[1].key != k2 {
		t.Fatalf("unexpected stored entries: %+v", s.entries)
	}

	s.Revoke(k1)
	if s.Valid(k1) {
		t.Fatal("revoked token must be immediately invalid")
	}
	if !s.Valid(k2) {
		t.Fatal("revoking one token must not affect another")
	}
	s.Revoke(k1)
	if !s.Valid(k2) {
		t.Fatal("repeat revoke must be a no-op")
	}
}

func TestSessionsNilAndZeroValue(t *testing.T) {
	var nilPool *Sessions
	if nilPool.Valid(Key("token")) {
		t.Fatal("nil Sessions must reject tokens")
	}
	nilPool.Revoke(Key("token"))

	var zero Sessions
	tok := zero.Issue()
	if !zero.Valid(Key(tok)) {
		t.Fatal("zero-value Sessions must validate issued token")
	}
	zero.Revoke(Key(tok))
	if zero.Valid(Key(tok)) {
		t.Fatal("zero-value Sessions must revoke token")
	}
}

func TestSessionsFixedTTL(t *testing.T) {
	start := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	now := start
	s := newSessions(func() time.Time { return now })

	tok := s.Issue()
	key := Key(tok)
	wantDeadline := start.Add(8 * time.Hour)
	if len(s.entries) != 1 {
		t.Fatalf("len(entries) = %d, want 1", len(s.entries))
	}
	if !s.entries[0].expires.Equal(wantDeadline) {
		t.Fatalf("deadline = %v, want %v", s.entries[0].expires, wantDeadline)
	}

	// Repeated Valid calls must not extend the fixed 8h TTL.
	now = start.Add(4 * time.Hour)
	if !s.Valid(key) {
		t.Fatal("token must be valid at 4h")
	}
	now = start.Add(8*time.Hour - time.Nanosecond)
	if !s.Valid(key) {
		t.Fatal("token must be valid just before 8h")
	}
	if !s.entries[0].expires.Equal(wantDeadline) {
		t.Fatalf("deadline changed to %v, want fixed %v", s.entries[0].expires, wantDeadline)
	}

	now = start.Add(8 * time.Hour)
	if s.Valid(key) {
		t.Fatal("token must expire at exact 8h boundary")
	}
	if len(s.entries) != 0 {
		t.Fatalf("expired entry not pruned: len = %d", len(s.entries))
	}

	now = start.Add(9 * time.Hour)
	if s.Valid(key) {
		t.Fatal("token must remain expired after 8h")
	}
}

func TestSessionsBoundedEvictOldestFirst(t *testing.T) {
	t.Run("advancing clock", func(t *testing.T) {
		now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
		s := newSessions(func() time.Time { return now })

		keys := make([]Digest, 0, maxSessions+2)
		for range maxSessions {
			keys = append(keys, Key(s.Issue()))
			now = now.Add(time.Minute)
		}
		if len(s.entries) != maxSessions {
			t.Fatalf("len(entries) = %d, want %d", len(s.entries), maxSessions)
		}
		for i, k := range keys {
			if !s.Valid(k) {
				t.Fatalf("session %d must be valid", i)
			}
		}

		keys = append(keys, Key(s.Issue()))
		now = now.Add(time.Minute)
		if len(s.entries) != maxSessions {
			t.Fatalf("len(entries) = %d, want %d", len(s.entries), maxSessions)
		}
		if s.Valid(keys[0]) {
			t.Fatal("oldest session 0 must be evicted")
		}
		for i := 1; i < len(keys); i++ {
			if !s.Valid(keys[i]) {
				t.Fatalf("session %d must remain valid", i)
			}
		}

		keys = append(keys, Key(s.Issue()))
		if s.Valid(keys[1]) {
			t.Fatal("oldest remaining session 1 must be evicted")
		}
		for i := 2; i < len(keys); i++ {
			if !s.Valid(keys[i]) {
				t.Fatalf("session %d must remain valid", i)
			}
		}
	})

	t.Run("same timestamp FIFO", func(t *testing.T) {
		fixed := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
		s := newSessions(func() time.Time { return fixed })

		const total = maxSessions + 3
		keys := make([]Digest, 0, total)
		for range total {
			keys = append(keys, Key(s.Issue()))
		}
		if len(s.entries) != maxSessions {
			t.Fatalf("len(entries) = %d, want %d", len(s.entries), maxSessions)
		}
		for i := range 3 {
			if s.Valid(keys[i]) {
				t.Fatalf("oldest session %d must be evicted", i)
			}
		}
		for i := 3; i < total; i++ {
			if !s.Valid(keys[i]) {
				t.Fatalf("session %d must remain valid", i)
			}
		}
	})

	t.Run("revoke frees slot before eviction", func(t *testing.T) {
		now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
		s := newSessions(func() time.Time { return now })

		keys := make([]Digest, 0, maxSessions+2)
		for range maxSessions {
			keys = append(keys, Key(s.Issue()))
			now = now.Add(time.Minute)
		}

		s.Revoke(keys[10])
		keys = append(keys, Key(s.Issue()))
		if !s.Valid(keys[0]) {
			t.Fatal("oldest session must not be evicted when a slot was freed by revoke")
		}
		if s.Valid(keys[10]) {
			t.Fatal("revoked session must remain invalid")
		}
		if !s.Valid(keys[maxSessions]) {
			t.Fatal("newly issued session must be valid")
		}

		keys = append(keys, Key(s.Issue()))
		if s.Valid(keys[0]) {
			t.Fatal("oldest session must be evicted once pool is full again")
		}
		if !s.Valid(keys[1]) || !s.Valid(keys[maxSessions+1]) {
			t.Fatal("surviving and newest sessions must be valid")
		}
	})
}

func TestSessionsPrunesExpiredBeforeEvicting(t *testing.T) {
	start := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	now := start
	s := newSessions(func() time.Time { return now })

	half := maxSessions / 2
	batchA := make([]Digest, 0, half)
	for range half {
		batchA = append(batchA, Key(s.Issue()))
	}

	now = start.Add(4 * time.Hour)
	batchB := make([]Digest, 0, half)
	for range half {
		batchB = append(batchB, Key(s.Issue()))
	}
	if len(s.entries) != maxSessions {
		t.Fatalf("len(entries) = %d, want %d", len(s.entries), maxSessions)
	}

	// At +8h batchA is expired while batchB has 4h left.
	now = start.Add(8 * time.Hour)
	fresh := Key(s.Issue())

	if len(s.entries) != half+1 {
		t.Fatalf("len(entries) = %d, want %d", len(s.entries), half+1)
	}
	for i, k := range batchA {
		if s.Valid(k) {
			t.Fatalf("expired batchA[%d] must be invalid", i)
		}
	}
	for i, k := range batchB {
		if !s.Valid(k) {
			t.Fatalf("live batchB[%d] must not be evicted when expired entries can be pruned", i)
		}
	}
	if !s.Valid(fresh) {
		t.Fatal("freshly issued session must be valid")
	}
}

func TestSessionsConcurrency(t *testing.T) {
	var clockMu sync.Mutex
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	s := newSessions(func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	})

	wantLen := 2 * len(rand.Text())
	const workers = 16
	const iters = 100

	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range iters {
				tok := s.Issue()
				if len(tok) != wantLen {
					t.Errorf("worker %d iter %d: token len = %d, want %d", id, i, len(tok), wantLen)
					return
				}
				key := Key(tok)
				_ = s.Valid(key)
				if i%3 == 0 {
					s.Revoke(key)
					if s.Valid(key) {
						t.Errorf("worker %d iter %d: revoked token still valid", id, i)
						return
					}
				}
				if i%10 == 0 {
					clockMu.Lock()
					now = now.Add(time.Hour)
					clockMu.Unlock()
				}
			}
		}(w)
	}
	wg.Wait()

	s.mu.Lock()
	n := len(s.entries)
	s.mu.Unlock()
	if n > maxSessions {
		t.Fatalf("len(entries) = %d, exceeds max %d", n, maxSessions)
	}
}
