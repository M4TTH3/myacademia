package server

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// clientIP returns the address used for sign-in rate limiting and logs.
// X-Forwarded-For counts only from a trusted proxy, and then the rightmost
// untrusted hop is the client, since anything left of it is client-written.
func (s *Server) clientIP(r *http.Request) string {
	peer := remoteAddr(r)
	if !peer.IsValid() {
		return r.RemoteAddr
	}
	if !s.trusted(peer) {
		return peer.String()
	}
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		a, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			break
		}
		a = a.Unmap()
		if !s.trusted(a) {
			return a.String()
		}
	}
	return peer.String()
}

// publicOrigin is the server's address as the client reached it, such as
// https://academia.example.com. From a trusted proxy X-Forwarded-Host
// counts, since a proxy may send its own Host.
func (s *Server) publicOrigin(r *http.Request) string {
	host := r.Host
	if peer := remoteAddr(r); peer.IsValid() && s.trusted(peer) {
		fwd, _, _ := strings.Cut(r.Header.Get("X-Forwarded-Host"), ",")
		if fwd = strings.TrimSpace(fwd); validHost(fwd) {
			host = fwd
		}
	}
	scheme := "https"
	if s.plainHTTP {
		scheme = "http"
	}
	return scheme + "://" + host
}

// validHost reports whether h is a plain host, with an optional port.
func validHost(h string) bool {
	if h == "" || len(h) > 255 {
		return false
	}
	for _, c := range h {
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune(".-:[]", c)
		if !ok {
			return false
		}
	}
	return true
}

// warnUntrustedXFF warns once when X-Forwarded-For comes from an untrusted
// peer. Then every client shares the proxy's address, and a few wrong
// sign-ins would lock the owner out. The header's value is not logged.
func (s *Server) warnUntrustedXFF(r *http.Request) {
	if r.Header.Get("X-Forwarded-For") == "" {
		return
	}
	peer := remoteAddr(r)
	if peer.IsValid() && s.trusted(peer) {
		return
	}
	s.untrustedXFF.Do(func() {
		s.log.Warn("a request came through a proxy that is not trusted (X-Forwarded-For from an untrusted peer); "+
			"if a reverse proxy is in front of the server, set -trusted-proxies to its address, "+
			"or all clients share one address for sign-in rate limiting",
			"peer", peer.String())
	})
}

func (s *Server) trusted(a netip.Addr) bool {
	for _, p := range s.trustedProxies {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func remoteAddr(r *http.Request) netip.Addr {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	a, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	return a.Unmap()
}
