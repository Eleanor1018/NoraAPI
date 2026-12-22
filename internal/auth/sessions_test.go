package auth

import (
	"crypto/rand"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestSessionsIssueValidAndRevoke(t *testing.T) {
	var s Sessions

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
				t.Fatal("unexpected token alphabet")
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
	synctest.Test(t, func(t *testing.T) {
		var s Sessions
		early := Key(s.Issue())
		time.Sleep(4 * time.Hour)
		later := Key(s.Issue())
		time.Sleep(4*time.Hour - time.Nanosecond)
		if !s.Valid(early) {
			t.Fatal("session expired early")
		}
		time.Sleep(time.Nanosecond)
		if s.Valid(early) || !s.Valid(later) || len(s.entries) != 1 {
			t.Fatal("access must not extend the fixed eight-hour lifetime")
		}
		time.Sleep(4 * time.Hour)
		fresh := Key(s.Issue())
		if len(s.entries) != 1 || !s.Valid(fresh) {
			t.Fatal("issuing must reclaim expired sessions")
		}
	})
}

func TestSessionsBoundedEvictOldestFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var s Sessions
		var keys [maxSessions + 2]Digest
		for i := range maxSessions {
			keys[i] = Key(s.Issue())
		}
		s.Revoke(keys[10])
		keys[maxSessions] = Key(s.Issue())
		if !s.Valid(keys[0]) {
			t.Fatal("available slot ignored")
		}
		// All sessions have the same timestamp. Insertion order decides eviction.
		keys[maxSessions+1] = Key(s.Issue())
		for i, k := range keys {
			if s.Valid(k) != (i != 0 && i != 10) {
				t.Fatalf("unexpected validity for session %d", i)
			}
		}
	})
}

func TestSessionsConcurrency(t *testing.T) {
	var s Sessions
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for i := range 100 {
				key := Key(s.Issue())
				if i%3 == 0 {
					s.Revoke(key)
					if s.Valid(key) {
						t.Error("revoked session still valid")
					}
				}
			}
		})
	}
	wg.Wait()
	if len(s.entries) > maxSessions {
		t.Fatal("exceeded session capacity")
	}
}
