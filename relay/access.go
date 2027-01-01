package relay

import (
	"errors"
	"net/http"
	"net/netip"
	"strings"
)

// AccessList says which addresses may use the relay. The zero value allows
// nobody.
type AccessList struct {
	everyone bool
	prefixes []netip.Prefix
}

func parseAccessList(value string) (AccessList, error) {
	if value == "*" {
		return AccessList{everyone: true}, nil
	}
	prefixes, err := parsePrefixes(value)
	if err != nil {
		return AccessList{}, err
	}
	if len(prefixes) == 0 {
		return AccessList{}, errors.New("is required: list the addresses allowed to use the relay, or * for everyone")
	}
	return AccessList{prefixes: prefixes}, nil
}

// Allows reports whether addr may use the relay.
func (l AccessList) Allows(addr netip.Addr) bool {
	return addr.IsValid() && (l.everyone || contains(l.prefixes, addr))
}

func contains(prefixes []netip.Prefix, addr netip.Addr) bool {
	for _, prefix := range prefixes {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// clientAddr returns the address a request comes from. Anyone can send an
// X-Forwarded-For header, so it counts only when the connection comes from a
// trusted proxy, and is read from the end, where that proxy appends. It reports
// false when a trusted proxy does not say who the client is.
func clientAddr(r *http.Request, trusted []netip.Prefix) (netip.Addr, bool) {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}, false
	}
	addr := peer.Addr().Unmap()
	if !contains(trusted, addr) {
		return addr, true
	}
	header := strings.Join(r.Header.Values("X-Forwarded-For"), ",")
	if header == "" {
		return netip.Addr{}, false
	}
	hops := strings.Split(header, ",")
	for i := len(hops) - 1; i >= 0; i-- {
		hop, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			return netip.Addr{}, false
		}
		addr = hop.Unmap()
		if !contains(trusted, addr) {
			break
		}
	}
	return addr, true
}
