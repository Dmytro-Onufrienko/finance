package security

import (
	"sync"
	"time"
)

// Limiter blocks a key (IP or username) after Max failures within Window, for Block.
//
// In-memory on purpose: two users, one process — no table, no writes on every
// failed login. A restart clears counters, which is acceptable here.
// ponytail: single-process map; move to SQLite if we ever run >1 instance.
type Limiter struct {
	Max    int
	Window time.Duration
	Block  time.Duration
	Now    func() time.Time

	mu sync.Mutex
	m  map[string]*entry
}

type entry struct {
	fails        []time.Time
	blockedUntil time.Time
}

func NewLimiter(maxFails int, window, block time.Duration) *Limiter {
	return &Limiter{Max: maxFails, Window: window, Block: block, m: map[string]*entry{}}
}

func (l *Limiter) now() time.Time {
	if l.Now != nil {
		return l.Now()
	}
	return time.Now()
}

// Allowed reports whether none of the keys is currently blocked.
func (l *Limiter) Allowed(keys ...string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	for _, k := range keys {
		if e := l.m[k]; e != nil && now.Before(e.blockedUntil) {
			return false
		}
	}
	return true
}

// Fail records a failed attempt for each key.
func (l *Limiter) Fail(keys ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	for _, k := range keys {
		e := l.m[k]
		if e == nil {
			e = &entry{}
			l.m[k] = e
		}
		recent := e.fails[:0]
		for _, t := range e.fails {
			if now.Sub(t) < l.Window {
				recent = append(recent, t)
			}
		}
		e.fails = append(recent, now)
		if len(e.fails) >= l.Max {
			e.blockedUntil = now.Add(l.Block)
			e.fails = nil
		}
	}
	l.gc(now)
}

// Reset clears a key after a successful login.
func (l *Limiter) Reset(keys ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, k := range keys {
		delete(l.m, k)
	}
}

// gc drops stale entries so the map can't grow without bound.
func (l *Limiter) gc(now time.Time) {
	for k, e := range l.m {
		if now.After(e.blockedUntil) && (len(e.fails) == 0 || now.Sub(e.fails[len(e.fails)-1]) >= l.Window) {
			delete(l.m, k)
		}
	}
}
