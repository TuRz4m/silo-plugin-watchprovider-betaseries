package relay

import (
	"fmt"
	"net/netip"
	"testing"
	"time"
)

var limiterStart = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

func countAllowed(l *limiter, requests int, address func(i int) string) int {
	allowed := 0
	for i := range requests {
		if ok, _ := l.allow(netip.MustParseAddr(address(i))); ok {
			allowed++
		}
	}
	return allowed
}

func TestLimiter(t *testing.T) {
	now := limiterStart
	l := newLimiter(limits{client: 2, total: 100}, time.Minute, func() time.Time { return now })
	a, b := netip.MustParseAddr("203.0.113.7"), netip.MustParseAddr("203.0.113.8")
	for range 2 {
		if ok, _ := l.allow(a); !ok {
			t.Fatal("refused under the limit")
		}
	}
	now = now.Add(20 * time.Second)
	if ok, wait := l.allow(a); ok || wait != 40*time.Second {
		t.Fatalf("got %v, wait %v; want a refusal for 40s", ok, wait)
	}
	if ok, _ := l.allow(b); !ok {
		t.Fatal("another address must have its own limit")
	}
	now = now.Add(time.Minute)
	if ok, _ := l.allow(a); !ok {
		t.Fatal("still refused after the window")
	}
}

func TestLimiterGroupsIPv6Networks(t *testing.T) {
	l := newLimiter(limits{client: 2, total: 1000}, time.Minute, time.Now)
	if got := countAllowed(l, 50, func(i int) string { return fmt.Sprintf("2001:db8::%x", i+1) }); got != 2 {
		t.Errorf("one /64 made %d requests, want 2", got)
	}
	l = newLimiter(limits{client: 2, total: 1000}, time.Minute, time.Now)
	if got := countAllowed(l, 500, func(i int) string { return fmt.Sprintf("2001:db8:0:%x::1", i) }); got != 2*networkFactor {
		t.Errorf("one /48 made %d requests, want %d", got, 2*networkFactor)
	}
	if ok, _ := l.allow(netip.MustParseAddr("203.0.113.7")); !ok {
		t.Error("one IPv6 network locked everyone else out")
	}
}

// BetaSeries sees every call with the same key, so their number has a limit
// whatever the number of clients.
func TestLimiterCapsTheTotalAndItsMemory(t *testing.T) {
	now := limiterStart
	l := newLimiter(limits{client: 2, total: 10}, time.Minute, func() time.Time { return now })
	address := func(i int) string { return fmt.Sprintf("10.0.%d.%d", i/250, i%250) }
	if got := countAllowed(l, 5000, address); got != 10 {
		t.Errorf("allowed %d requests, want 10", got)
	}
	for range 5 {
		now = now.Add(time.Minute)
		countAllowed(l, 5000, address)
	}
	if len(l.windows) > 50 {
		t.Errorf("%d entries are kept", len(l.windows))
	}
}

func TestRefusedRequestsDoNotUseUpTheTotal(t *testing.T) {
	l := newLimiter(limits{client: 2, total: 10}, time.Minute, time.Now)
	countAllowed(l, 100, func(int) string { return "203.0.113.7" })
	if ok, _ := l.allow(netip.MustParseAddr("203.0.113.8")); !ok {
		t.Error("one noisy client used up everyone's requests")
	}
}
