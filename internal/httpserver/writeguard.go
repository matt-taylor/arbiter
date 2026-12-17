package httpserver

import (
	"context"
	"fmt"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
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

// SameOriginWrite refuses cross-site writes made with the user's own cookie (CSRF).
// Gatekeeper's session cookie is SameSite=Lax on the shared parent domain, so a page
// on any sibling subdomain is "same-site" and the browser sends the cookie with its
// POST. Three checks, all from headers browsers set and scripts cannot forge:
//
//   - POST and PATCH must be Content-Type application/json. A cross-origin JSON
//     request needs a CORS preflight, which Arbiter never answers, so the browser
//     does not send it. (The screens always send JSON; see frontend/src/lib/api.ts.)
//   - Sec-Fetch-Site, when present, must be same-origin or none.
//   - Origin, when present, must name the request's own host.
//
// Clients that are not browsers (curl, scripts) send neither header and pass the
// last two checks; they still need the JSON type and, through ViaNginx and
// RequireScope, a trusted peer and the admin scope.
func SameOriginWrite(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost || r.Method == http.MethodPatch {
			mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if err != nil || mt != "application/json" {
				writeJSONError(w, http.StatusUnsupportedMediaType,
					"Changes must be sent as application/json", "")
				return
			}
		}
		if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
			writeJSONError(w, http.StatusForbidden, "Cross-site changes are refused", "")
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			if err != nil || u.Host == "" || !strings.EqualFold(hostOnly(u.Host), hostOnly(r.Host)) {
				writeJSONError(w, http.StatusForbidden, "Cross-site changes are refused", "")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func hostOnly(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return h
	}
	return hostport
}
