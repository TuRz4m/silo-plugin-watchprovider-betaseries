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

var (
	errBadPeer         = errors.New("the connection has no valid address")
	errUntrustedProxy  = errors.New("X-Forwarded-For came from an address that is not in " + envTrustedProxies)
	errNoForwardedAddr = errors.New("the trusted proxy sent no valid X-Forwarded-For")
)

// clientAddr returns the address a request comes from. Anyone can send an
// X-Forwarded-For header, so only a trusted proxy may, and it is read from the
// end, where that proxy appends. From anyone else the header is an error rather
// than ignored: it usually means the proxy is missing from the settings, and
// using its address would make every visitor look like the same client.
func clientAddr(r *http.Request, trusted []netip.Prefix) (netip.Addr, error) {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}, errBadPeer
	}
	addr := peer.Addr().Unmap()
	forwarded := r.Header.Values("X-Forwarded-For")
	if !contains(trusted, addr) {
		if len(forwarded) > 0 {
			return netip.Addr{}, errUntrustedProxy
		}
		return addr, nil
	}
	hops := strings.Split(strings.Join(forwarded, ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		hop, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			return netip.Addr{}, errNoForwardedAddr
		}
		addr = hop.Unmap()
		if !contains(trusted, addr) {
			break
		}
	}
	return addr, nil
}
