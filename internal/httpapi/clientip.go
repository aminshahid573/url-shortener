package httpapi

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// clientIP finds the address of the client that sent a request.
//
// X-Forwarded-For is only honoured when the direct peer is a trusted proxy.
// The header is then read right to left and the first address that is not a
// trusted proxy is used, so a client cannot spoof its address by sending the
// header itself.
type clientIP struct {
	trusted []netip.Prefix
}

func (c clientIP) resolve(r *http.Request) netip.Addr {
	peer := parseAddr(r.RemoteAddr)
	if !peer.IsValid() || !c.isTrusted(peer) {
		return peer
	}

	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		addr := parseAddr(strings.TrimSpace(hops[i]))
		if !addr.IsValid() {
			break
		}
		if !c.isTrusted(addr) {
			return addr
		}
		peer = addr
	}
	return peer
}

func (c clientIP) isTrusted(addr netip.Addr) bool {
	for _, p := range c.trusted {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

func parseAddr(s string) netip.Addr {
	if host, _, err := net.SplitHostPort(s); err == nil {
		s = host
	}
	addr, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Addr{}
	}
	return addr.Unmap()
}
