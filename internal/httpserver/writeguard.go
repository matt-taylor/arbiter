package httpserver

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// Write guard (edge plan N14).
//
// Arbiter's policy writes (POST, PATCH, DELETE under /api/v1/policies) and the
// Killswitch block-ip proxy change what the edge lets through. Before this guard
// they had no check of their own: anyone who could reach Arbiter's listener could
// call them. The guard adds two checks, both required:
//
//  1. The request came through nginx: the TCP peer address (the real socket peer,
//     captured before chi's RealIP rewrites RemoteAddr from X-Real-IP) is in
//     ARBITER_WRITE_PEERS. nginx strips client X-Identity-* headers and sets them
//     from Gatekeeper's answer, so identity headers are trusted only from it.
//  2. For policy writes, the identity nginx forwarded holds the Gatekeeper scope
//     arbiter:policies:admin (X-Identity-Scopes). block-ip keeps its own
//     killswitch:rules:admin check in its handler.
//
// Fail closed: with ARBITER_WRITE_PEERS empty or unset, every guarded request is
// refused. Reads are not guarded.

// PolicyAdminScope is the Gatekeeper scope that allows changing Arbiter policies.
// It is defined in Gatekeeper's config/policy/arbiter.yml (group arbiter_admins).
const PolicyAdminScope = "arbiter:policies:admin"

type peerKey struct{}

// CapturePeer stores the socket peer address in the request context. It must run
// before middleware.RealIP, which overwrites r.RemoteAddr from client-settable headers.
func CapturePeer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), peerKey{}, r.RemoteAddr)))
	})
}

func peerAddr(r *http.Request) (netip.Addr, bool) {
	raw, ok := r.Context().Value(peerKey{}).(string)
	if !ok {
		return netip.Addr{}, false
	}
	host, _, err := net.SplitHostPort(raw)
	if err != nil {
		host = raw
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

// ParseWritePeers parses a comma-separated list of IP addresses or CIDR prefixes.
func ParseWritePeers(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, item := range strings.Split(s, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if strings.Contains(item, "/") {
			p, err := netip.ParsePrefix(item)
			if err != nil {
				return nil, fmt.Errorf("ARBITER_WRITE_PEERS: %q: %w", item, err)
			}
			out = append(out, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(item)
		if err != nil {
			return nil, fmt.Errorf("ARBITER_WRITE_PEERS: %q: %w", item, err)
		}
		a = a.Unmap()
		out = append(out, netip.PrefixFrom(a, a.BitLen()))
	}
	return out, nil
}

// WriteGuard holds the allowed write peers.
type WriteGuard struct {
	Peers []netip.Prefix
}

func (g WriteGuard) peerAllowed(r *http.Request) bool {
	addr, ok := peerAddr(r)
	if !ok {
		return false
	}
	for _, p := range g.Peers {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// ViaNginx refuses requests whose socket peer is not an allowed write peer.
func (g WriteGuard) ViaNginx(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !g.peerAllowed(r) {
			writeJSONError(w, http.StatusForbidden,
				"Changes are only accepted through the edge proxy", "")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RequireScope refuses requests whose forwarded identity lacks scope. Use it after
// ViaNginx, which is what makes the X-Identity-Scopes header trustworthy.
func RequireScope(scope string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !hasScope(r.Header.Get("X-Identity-Scopes"), scope) {
				writeJSONError(w, http.StatusForbidden,
					fmt.Sprintf("Insufficient permissions: %s required", scope), "")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
