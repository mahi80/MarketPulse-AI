package httpapi

import (
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const defaultRateLimiterMaxEntries = 4096

// rateLimiter implements bounded per-key authentication attempt tracking with a
// progressive cooldown: once max failures occur inside window, the key is
// blocked for baseLock, doubling on each subsequent lock episode up to maxLock.
// The backing map is capped at maxEntries; idle entries are pruned and, if the
// cap is still reached, the oldest entry is evicted so memory cannot grow with
// attacker-controlled keys.
type rateLimiter struct {
	mu         sync.Mutex
	entries    map[string]*rateBucket
	max        int
	window     time.Duration
	base       time.Duration
	maxLock    time.Duration
	maxEntries int
	now        func() time.Time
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
		entries:    make(map[string]*rateBucket),
		max:        max,
		window:     window,
		base:       baseLock,
		maxLock:    maxLock,
		maxEntries: defaultRateLimiterMaxEntries,
		now:        time.Now,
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
	b, exists := l.entries[key]
	if !exists {
		l.makeRoomLocked(now)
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

func (l *rateLimiter) makeRoomLocked(now time.Time) {
	if l.maxEntries <= 0 {
		l.maxEntries = defaultRateLimiterMaxEntries
	}
	if len(l.entries) < l.maxEntries {
		return
	}
	l.pruneLocked(now)
	for len(l.entries) >= l.maxEntries {
		if !l.evictOldestLocked(now) {
			break
		}
	}
}

func (l *rateLimiter) pruneLocked(now time.Time) {
	for k, v := range l.entries {
		if now.Before(v.blockedUntil) {
			continue
		}
		if now.Sub(v.lastSeen) > 2*l.window {
			delete(l.entries, k)
		}
	}
}

func (l *rateLimiter) evictOldestLocked(now time.Time) bool {
	var victim string
	var oldest time.Time
	found := false
	// Prefer evicting idle/unblocked entries before active blocks.
	for k, v := range l.entries {
		if now.Before(v.blockedUntil) {
			continue
		}
		if !found || v.lastSeen.Before(oldest) {
			victim, oldest, found = k, v.lastSeen, true
		}
	}
	if !found {
		for k, v := range l.entries {
			if !found || v.lastSeen.Before(oldest) {
				victim, oldest, found = k, v.lastSeen, true
			}
		}
	}
	if !found {
		return false
	}
	delete(l.entries, victim)
	return true
}

// parseTrustedProxies parses a comma-separated list of IPs or CIDRs whose
// X-Forwarded-For header is trusted. An empty value means no proxy is trusted.
func parseTrustedProxies(raw string) ([]*net.IPNet, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	nets := make([]*net.IPNet, 0, len(parts))
	for i, part := range parts {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		if strings.Contains(p, "/") {
			_, ipnet, err := net.ParseCIDR(p)
			if err != nil {
				return nil, fmt.Errorf("trusted proxy entry %d is not a valid CIDR", i+1)
			}
			nets = append(nets, ipnet)
			continue
		}
		ip := net.ParseIP(strings.Trim(p, "[]"))
		if ip == nil {
			return nil, fmt.Errorf("trusted proxy entry %d is not a valid IP or CIDR", i+1)
		}
		if v4 := ip.To4(); v4 != nil {
			nets = append(nets, &net.IPNet{IP: v4, Mask: net.CIDRMask(32, 32)})
		} else {
			nets = append(nets, &net.IPNet{IP: ip, Mask: net.CIDRMask(128, 128)})
		}
	}
	return nets, nil
}

func ipInTrustedProxies(ip net.IP, trusted []*net.IPNet) bool {
	for _, n := range trusted {
		if n != nil && n.Contains(ip) {
			return true
		}
	}
	return false
}

// parseClientIP accepts a bare IP, bracketed IPv6, or host:port form and
// strips any IPv6 zone identifier.
func parseClientIP(raw string) net.IP {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	if host, _, err := net.SplitHostPort(s); err == nil {
		s = host
	}
	s = strings.TrimSpace(strings.Trim(strings.Trim(s, "[]"), "[]"))
	if i := strings.LastIndexByte(s, '%'); i >= 0 {
		s = s[:i]
	}
	return net.ParseIP(s)
}

// normalizeClientIP returns a stable per-client rate-limit key. IPv4 uses the
// exact address; IPv6 is grouped by /64 so rotating within a typical customer
// prefix does not evade limits.
func normalizeClientIP(ip net.IP) string {
	if ip == nil {
		return "unknown"
	}
	if v4 := ip.To4(); v4 != nil {
		return v4.String()
	}
	if len(ip) == net.IPv6len {
		return ip.Mask(net.CIDRMask(64, 128)).String() + "/64"
	}
	return ip.String()
}

// clientSource derives the rate-limit source key. Forwarded headers are ignored
// unless the direct peer is listed in TRUSTED_PROXIES; then the rightmost
// untrusted X-Forwarded-For hop is used so client-supplied prefixes cannot
// spoof the source or bypass limits behind a reverse proxy.
func (s *Server) clientSource(r *http.Request) string {
	if r == nil {
		return "unknown"
	}
	remoteIP := parseClientIP(r.RemoteAddr)
	if remoteIP == nil {
		return "unknown"
	}
	if s == nil || !ipInTrustedProxies(remoteIP, s.trustedProxies) {
		return normalizeClientIP(remoteIP)
	}
	xffValues := r.Header.Values("X-Forwarded-For")
	if len(xffValues) == 0 {
		return normalizeClientIP(remoteIP)
	}
	hops := make([]string, 0, len(xffValues))
	for _, value := range xffValues {
		hops = append(hops, strings.Split(value, ",")...)
	}
	for i := len(hops) - 1; i >= 0; i-- {
		hop := strings.TrimSpace(hops[i])
		if hop == "" {
			continue
		}
		ip := parseClientIP(hop)
		if ip == nil {
			// Malformed forwarded input should not let an attacker rotate
			// arbitrary bucket keys; fail closed into a stable bucket.
			return "invalid-xff"
		}
		if ipInTrustedProxies(ip, s.trustedProxies) {
			continue
		}
		return normalizeClientIP(ip)
	}
	return normalizeClientIP(remoteIP)
}
