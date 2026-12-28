package httpapi

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// rateLimiter implements bounded per-key authentication attempt tracking with a
// progressive cooldown: once max failures occur inside window, the key is
// blocked for baseLock, doubling on each subsequent lock episode up to maxLock.
type rateLimiter struct {
	mu      sync.Mutex
	entries map[string]*rateBucket
	max     int
	window  time.Duration
	base    time.Duration
	maxLock time.Duration
	now     func() time.Time
}

type rateBucket struct {
	failures     int
	firstFailure time.Time
	blockedUntil time.Time
	locks        int
	lastSeen     time.Time
}

func newRateLimiter(max int, window, baseLock, maxLock time.Duration) *rateLimiter {
	if max <= 0 {
		max = 5
	}
	if window <= 0 {
		window = 15 * time.Minute
	}
	if baseLock <= 0 {
		baseLock = 30 * time.Second
	}
	if maxLock < baseLock {
		maxLock = baseLock
	}
	return &rateLimiter{
		entries: make(map[string]*rateBucket),
		max:     max,
		window:  window,
		base:    baseLock,
		maxLock: maxLock,
		now:     time.Now,
	}
}

// Blocked reports whether key is currently in cooldown and for how long.
func (l *rateLimiter) Blocked(key string) (bool, time.Duration) {
	if l == nil {
		return false, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.entries[key]
	if b == nil {
		return false, 0
	}
	now := l.now()
	if now.Before(b.blockedUntil) {
		return true, b.blockedUntil.Sub(now)
	}
	return false, 0
}

// Fail records one failed attempt and returns whether the key is now blocked.
func (l *rateLimiter) Fail(key string) (bool, time.Duration) {
	if l == nil {
		return false, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	b := l.entries[key]
	if b == nil {
		b = &rateBucket{}
		l.entries[key] = b
	}
	b.lastSeen = now
	if !b.firstFailure.IsZero() && now.Sub(b.firstFailure) > l.window {
		b.failures = 0
		b.firstFailure = time.Time{}
	}
	if b.firstFailure.IsZero() {
		b.firstFailure = now
	}
	b.failures++
	if b.failures >= l.max {
		b.locks++
		delay := l.base
		for i := 1; i < b.locks && delay < l.maxLock; i++ {
			delay *= 2
		}
		if delay > l.maxLock {
			delay = l.maxLock
		}
		b.blockedUntil = now.Add(delay)
		b.failures = 0
		b.firstFailure = time.Time{}
		// Opportunistically drop idle entries to bound memory.
		if len(l.entries) > 4096 {
			for k, v := range l.entries {
				if now.Sub(v.lastSeen) > 2*l.window && !now.Before(v.blockedUntil) {
					delete(l.entries, k)
				}
			}
		}
		return true, delay
	}
	return false, 0
}

// Success clears tracking for key after a valid authentication.
func (l *rateLimiter) Success(key string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	delete(l.entries, key)
	l.mu.Unlock()
}

// clientSource extracts the peer address without port for per-source limits.
// Forwarded headers are intentionally not trusted by default.
func clientSource(r *http.Request) string {
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil && host != "" {
		return host
	}
	host = strings.TrimSpace(r.RemoteAddr)
	if host == "" {
		return "unknown"
	}
	return host
}
