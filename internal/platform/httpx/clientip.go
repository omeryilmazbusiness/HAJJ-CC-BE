package httpx

import (
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"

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
	log     *slog.Logger
	once    sync.Once
}

func NewClientIPResolver(trustedProxies []netip.Prefix) *ClientIPResolver {
	return &ClientIPResolver{trusted: trustedProxies}
}

// WithLog says once, at the first request that came through a proxy, whether
// the limits see the clients or only the proxy. Without TRUSTED_PROXIES all
// clients of a proxy share one limit, and nothing else would tell. No client
// address is logged, only that of the proxy.
func (c *ClientIPResolver) WithLog(log *slog.Logger) *ClientIPResolver {
	c.log = log
	return c
}

func (c *ClientIPResolver) report(r *http.Request, resolved string) {
	if c.log == nil || r.Header.Get("X-Forwarded-For") == "" {
		return
	}
	c.once.Do(func() {
		peer, _, _ := net.SplitHostPort(r.RemoteAddr)
		if addr, err := netip.ParseAddr(resolved); err == nil && public(addr) {
			c.log.Info("rate limits see the client addresses", slog.String("proxy", peer))
			return
		}
		c.log.Warn("rate limits see only the proxy: add its network to TRUSTED_PROXIES", slog.String("proxy", peer))
	})
}

// shared is the carrier network (RFC 6598) that platforms use inside.
var shared = netip.MustParsePrefix("100.64.0.0/10")

func public(addr netip.Addr) bool {
	return addr.IsGlobalUnicast() && !addr.IsPrivate() && !shared.Contains(addr)
}

// Resolve returns the client address, or "" if the peer address is unusable.
func (c *ClientIPResolver) Resolve(r *http.Request) string {
	resolved := c.resolve(r)
	c.report(r, resolved)
	return resolved
}

func (c *ClientIPResolver) resolve(r *http.Request) string {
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
