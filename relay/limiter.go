package relay

import (
	"net/netip"
	"sync"
	"time"
)

// networkFactor is how many clients' worth of requests an IPv6 /48 may make.
// Such a network is easy to get and holds 65,536 clients.
const networkFactor = 10

// limits are the requests allowed per window.
type limits struct {
	client int // by one client
	total  int // by all clients together
}

// limiter counts requests in fixed windows. Only allowed requests are counted,
// so the total also bounds how many clients it remembers.
type limiter struct {
	limits limits
	window time.Duration
	now    func() time.Time

	mu        sync.Mutex
	windows   map[netip.Prefix]usage
	nextSweep time.Time
}

type usage struct {
	start time.Time
	count int
}

type rule struct {
	group netip.Prefix // the zero prefix is everyone
	limit int
}

func newLimiter(limits limits, window time.Duration, now func() time.Time) *limiter {
	return &limiter{limits: limits, window: window, now: now, windows: map[netip.Prefix]usage{}}
}

// allow counts one request. When it refuses, it returns how long to wait.
func (l *limiter) allow(addr netip.Addr) (bool, time.Duration) {
	rules := l.rules(addr)
	now := l.now()

	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweep(now)
	for _, rule := range rules {
		if current := l.current(rule.group, now); current.count >= rule.limit {
			return false, current.start.Add(l.window).Sub(now)
		}
	}
	for _, rule := range rules {
		current := l.current(rule.group, now)
		l.windows[rule.group] = usage{start: current.start, count: current.count + 1}
	}
	return true, 0
}

// rules returns the limits that apply to a client. IPv6 clients are counted by
// /64, since one client usually controls a whole /64.
func (l *limiter) rules(addr netip.Addr) []rule {
	everyone := rule{limit: l.limits.total}
	addr = addr.WithZone("")
	if addr.Is4() {
		return []rule{{group(addr, 32), l.limits.client}, everyone}
	}
	return []rule{
		{group(addr, 64), l.limits.client},
		{group(addr, 48), l.limits.client * networkFactor},
		everyone,
	}
}

func group(addr netip.Addr, bits int) netip.Prefix {
	return netip.PrefixFrom(addr, bits).Masked()
}

func (l *limiter) current(group netip.Prefix, now time.Time) usage {
	if current, known := l.windows[group]; known && now.Sub(current.start) < l.window {
		return current
	}
	return usage{start: now}
}

// sweep forgets ended windows, once per window.
func (l *limiter) sweep(now time.Time) {
	if now.Before(l.nextSweep) {
		return
	}
	for group, entry := range l.windows {
		if now.Sub(entry.start) >= l.window {
			delete(l.windows, group)
		}
	}
	l.nextSweep = now.Add(l.window)
}
