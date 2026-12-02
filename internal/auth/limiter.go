package auth

import (
	"sync"
	"time"
)

// Limiter blocks a key after too many failures within a window.
type Limiter struct {
	max    int
	window time.Duration
	block  time.Duration

	mu sync.Mutex
	m  map[string]*entry
}

type entry struct {
	fails        int
	first        time.Time
	blockedUntil time.Time
}

// NewLimiter allows max failures per window, then blocks for block.
func NewLimiter(max int, window, block time.Duration) *Limiter {
	return &Limiter{max: max, window: window, block: block, m: map[string]*entry{}}
}

// Blocked returns how long key is still blocked.
func (l *Limiter) Blocked(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e, ok := l.m[key]; ok {
		if d := time.Until(e.blockedUntil); d > 0 {
			return d
		}
	}
	return 0
}

// Remaining returns the attempts left before a block.
func (l *Limiter) Remaining(key string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.m[key]
	if !ok || time.Since(e.first) > l.window {
		return l.max
	}
	return l.max - e.fails
}

// Fail records a failure and reports whether key is now blocked.
func (l *Limiter) Fail(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	e, ok := l.m[key]
	if !ok || now.Sub(e.first) > l.window {
		e = &entry{first: now}
		l.m[key] = e
	}
	e.fails++
	if e.fails >= l.max {
		e.blockedUntil = now.Add(l.block)
		e.fails = 0
		e.first = now
		return true
	}
	if len(l.m) > 10000 {
		for k, v := range l.m {
			if now.Sub(v.first) > l.window && now.After(v.blockedUntil) {
				delete(l.m, k)
			}
		}
	}
	return false
}

// Reset clears a key after a success.
func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	delete(l.m, key)
	l.mu.Unlock()
}

// Bucket is a token-bucket rate limiter per key.
type Bucket struct {
	rate  float64 // tokens per second
	burst float64
	mu    sync.Mutex
	m     map[string]*bucket
}

type bucket struct {
	tokens float64
	last   time.Time
}

// NewBucket allows rate requests per second with the given burst.
func NewBucket(rate, burst float64) *Bucket {
	return &Bucket{rate: rate, burst: burst, m: map[string]*bucket{}}
}

// Allow takes one token for key.
func (b *Bucket) Allow(key string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	k, ok := b.m[key]
	if !ok {
		k = &bucket{tokens: b.burst, last: now}
		b.m[key] = k
		if len(b.m) > 20000 {
			for kk, v := range b.m {
				if now.Sub(v.last) > time.Minute {
					delete(b.m, kk)
				}
			}
		}
	}
	k.tokens += now.Sub(k.last).Seconds() * b.rate
	if k.tokens > b.burst {
		k.tokens = b.burst
	}
	k.last = now
	if k.tokens < 1 {
		return false
	}
	k.tokens--
	return true
}
