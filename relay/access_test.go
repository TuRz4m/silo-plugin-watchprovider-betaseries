package relay

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestAccessList(t *testing.T) {
	open, err := parseAccessList("*")
	if err != nil || !open.Allows(netip.MustParseAddr("198.51.100.1")) {
		t.Fatal("* must allow everyone")
	}
	if (AccessList{}).Allows(netip.MustParseAddr("127.0.0.1")) {
		t.Fatal("an empty list must allow nobody")
	}
	if open.Allows(netip.Addr{}) {
		t.Fatal("an unknown address must never be allowed")
	}
}

func TestClientAddr(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("172.18.0.1/32"), netip.MustParsePrefix("10.0.0.2/32")}
	for name, c := range map[string]struct {
		peer      string
		forwarded []string
		want      string // empty: must be refused
	}{
		"direct":                     {"203.0.113.7:5000", nil, "203.0.113.7"},
		"header from anyone else":    {"198.51.100.9:5000", []string{"203.0.113.7"}, ""},
		"empty header, anyone else":  {"198.51.100.9:5000", []string{""}, ""},
		"through the proxy":          {"172.18.0.1:5000", []string{"203.0.113.7"}, "203.0.113.7"},
		"fake header kept by proxy":  {"172.18.0.1:5000", []string{"203.0.113.7, 198.51.100.9"}, "198.51.100.9"},
		"header sent twice":          {"172.18.0.1:5000", []string{"203.0.113.7", "198.51.100.9"}, "198.51.100.9"},
		"two proxies":                {"172.18.0.1:5000", []string{"203.0.113.7, 10.0.0.2"}, "203.0.113.7"},
		"IPv4 written as IPv6":       {"[::ffff:172.18.0.1]:5000", []string{"::ffff:203.0.113.7"}, "203.0.113.7"},
		"client shares a proxy IP":   {"172.18.0.1:5000", []string{"10.0.0.2"}, "10.0.0.2"},
		"proxy without the header":   {"172.18.0.1:5000", nil, ""},
		"proxy with a broken header": {"172.18.0.1:5000", []string{"203.0.113.7, nonsense"}, ""},
		"broken peer":                {"nonsense", nil, ""},
	} {
		t.Run(name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/v1/device", nil)
			r.RemoteAddr = c.peer
			for _, value := range c.forwarded {
				r.Header.Add("X-Forwarded-For", value)
			}
			got, err := clientAddr(r, trusted)
			if (err == nil) != (c.want != "") || (err == nil && got.String() != c.want) {
				t.Fatalf("got %v %v, want %q", got, err, c.want)
			}
		})
	}
}
