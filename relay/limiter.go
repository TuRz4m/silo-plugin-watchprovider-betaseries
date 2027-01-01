package relay

import (
	"net/netip"
	"sync"
	"time"
)

// maxTracked bounds the limiter's memory.
const maxTracked = 10_000

// limiter allows each client a number of requests per window. IPv6 clients are
// counted by /64, since one client usually controls a whole /64.
type limiter struct {
	limit  int
	window time.Duration
	now    func() time.Time

	mu      sync.Mutex
	windows map[netip.Prefix]usage
}

type usage struct {
	start time.Time
	count int
}

func newLimiter(limit int, window time.Duration, now func() time.Time) *limiter {
	return &limiter{limit: limit, window: window, now: now, windows: map[netip.Prefix]usage{}}
}

// allow counts one request. When it refuses, it returns how long to wait.
func (l *limiter) allow(addr netip.Addr) (bool, time.Duration) {
	key := clientKey(addr)
	now := l.now()

	l.mu.Lock()
	defer l.mu.Unlock()
	current, known := l.windows[key]
	if !known && len(l.windows) >= maxTracked {
		l.dropExpired(now)
		if len(l.windows) >= maxTracked {
			return false, l.window
		}
	}
	if !known || now.Sub(current.start) >= l.window {
		current = usage{start: now}
	}
	if current.count >= l.limit {
		return false, current.start.Add(l.window).Sub(now)
	}
	l.windows[key] = usage{start: current.start, count: current.count + 1}
	return true, 0
}

func (l *limiter) dropExpired(now time.Time) {
	for key, entry := range l.windows {
		if now.Sub(entry.start) >= l.window {
			delete(l.windows, key)
		}
	}
}

func clientKey(addr netip.Addr) netip.Prefix {
	bits := addr.BitLen()
	if addr.Is6() {
		bits = 64
	}
	return netip.PrefixFrom(addr.WithZone(""), bits).Masked()
}
