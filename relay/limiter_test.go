package relay

import (
	"net/netip"
	"testing"
	"time"
)

func TestLimiter(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	l := newLimiter(2, time.Minute, func() time.Time { return now })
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

func TestLimiterGroupsAnIPv6Network(t *testing.T) {
	l := newLimiter(1, time.Minute, time.Now)
	l.allow(netip.MustParseAddr("2001:db8::1"))
	if ok, _ := l.allow(netip.MustParseAddr("2001:db8::2")); ok {
		t.Fatal("addresses of one /64 must share a limit")
	}
}

func TestLimiterMemoryIsBounded(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	l := newLimiter(1, time.Minute, func() time.Time { return now })
	addr := netip.MustParseAddr("10.0.0.0")
	for range maxTracked {
		l.allow(addr)
		addr = addr.Next()
	}
	if ok, _ := l.allow(addr); ok {
		t.Fatal("a full table must refuse new addresses")
	}
	now = now.Add(2 * time.Minute)
	if ok, _ := l.allow(addr); !ok || len(l.windows) != 1 {
		t.Fatalf("expired entries were not dropped: %d left", len(l.windows))
	}
}
