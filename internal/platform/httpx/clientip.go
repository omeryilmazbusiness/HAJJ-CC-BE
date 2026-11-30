package httpx

import (
	"net"
	"net/http"
	"net/netip"
	"strings"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/reqinfo"
)

const maxUserAgentLength = 256

// ClientIPResolver finds the address a request really came from when the API
// sits behind reverse proxies.
//
// X-Forwarded-For is client-controlled, so it is believed only when the
// directly connected peer is a trusted proxy, and then only as far back as
// the first address that is not one. With no trusted proxies configured the
// header is ignored altogether.
type ClientIPResolver struct {
	trusted []netip.Prefix
}

func NewClientIPResolver(trustedProxies []netip.Prefix) *ClientIPResolver {
	return &ClientIPResolver{trusted: trustedProxies}
}

// Resolve returns the client address, or "" if the peer address is unusable.
func (c *ClientIPResolver) Resolve(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return ""
	}
	peer = peer.Unmap()
	if !c.isTrusted(peer) {
		return peer.String()
	}

	// Each proxy appends the address it received the request from, so the
	// chain is read right to left: the closest hop is the most credible.
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		addr, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			break // malformed: nothing further left can be believed
		}
		if addr = addr.Unmap(); !c.isTrusted(addr) {
			return addr.String()
		}
	}
	return peer.String()
}

func (c *ClientIPResolver) isTrusted(addr netip.Addr) bool {
	for _, prefix := range c.trusted {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// RequestInfo makes the request id, client address and user agent available
// to code that knows nothing about HTTP. It must run inside RequestID.
func RequestInfo(ips *ClientIPResolver) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			agent := r.UserAgent()
			if len(agent) > maxUserAgentLength {
				agent = agent[:maxUserAgentLength]
			}
			ctx := reqinfo.With(r.Context(), reqinfo.Info{
				RequestID: RequestIDFrom(r.Context()),
				ClientIP:  ips.Resolve(r),
				UserAgent: strings.ToValidUTF8(agent, ""),
			})
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
