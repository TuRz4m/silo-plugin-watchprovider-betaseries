package relay

import (
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"
)

const (
	// lookupsPerMinute bounds the ratings read from BetaSeries, each with one or
	// two calls. Two servers that fill their libraries need 240.
	lookupsPerMinute = 400
	// maxLookups also bounds memory, as an answer can take several MB.
	maxLookups  = 16
	busyDelay   = 5 * time.Second
	maxPause    = time.Hour
	defaultWait = time.Minute // when BetaSeries does not say
)

// lookupGate decides when a rating may be read from BetaSeries. Logins use the
// same key, so ratings must not use up what BetaSeries allows.
type lookupGate struct {
	slots  chan struct{}
	budget *limiter
	now    func() time.Time

	mu          sync.Mutex
	pausedUntil time.Time
}

func newLookupGate(atOnce, perMinute int, now func() time.Time) *lookupGate {
	return &lookupGate{
		slots:  make(chan struct{}, atOnce),
		budget: newLimiter(limits{client: perMinute, total: perMinute}, limitWindow, now),
		now:    now,
	}
}

// enter starts a lookup, which ends with leave. If leave is nil, the lookup is
// refused and wait says for how long.
func (g *lookupGate) enter() (leave func(), wait time.Duration) {
	if wait := g.pauseLeft(); wait > 0 {
		return nil, wait
	}
	select {
	case g.slots <- struct{}{}:
	default:
		return nil, busyDelay
	}
	leave = func() { <-g.slots }
	// The budget is shared, so everyone counts as the same client.
	if allowed, wait := g.budget.allow(netip.IPv4Unspecified()); !allowed {
		leave()
		return nil, wait
	}
	return leave, 0
}

func (g *lookupGate) pauseLeft() time.Duration {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.pausedUntil.Sub(g.now())
}

// pause refuses lookups for as long as BetaSeries asks, up to an hour, and
// returns that time.
func (g *lookupGate) pause(retryAfter string) time.Duration {
	now := g.now()
	wait := min(readRetryAfter(retryAfter, now), maxPause)
	g.mu.Lock()
	defer g.mu.Unlock()
	if until := now.Add(wait); until.After(g.pausedUntil) {
		g.pausedUntil = until
	}
	return wait
}

// readRetryAfter reads the header, in seconds or as a date.
func readRetryAfter(value string, now time.Time) time.Duration {
	var wait time.Duration
	if seconds, err := strconv.ParseInt(value, 10, 32); err == nil {
		wait = time.Duration(seconds) * time.Second
	} else if date, err := http.ParseTime(value); err == nil {
		wait = date.Sub(now)
	}
	if wait <= 0 {
		return defaultWait
	}
	return wait
}
