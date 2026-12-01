package httpx

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

const (
	corsAllowedMethods = "GET, POST, PUT, PATCH, DELETE"
	corsAllowedHeaders = "Authorization, Content-Type, Idempotency-Key, X-Request-ID, X-Tenant, X-QR-Session"
	corsExposedHeaders = "Location, Retry-After, X-Request-ID"
	corsMaxAgeSeconds  = "600"
)

// CORSPolicy decides which browser origins may call the API.
//
// The API authenticates with bearer tokens, never cookies, so credentials are
// not allowed across origins and a foreign origin gains nothing by itself.
// The allow-list still matters: it keeps other sites from scripting the API
// with a token they have obtained some other way.
type CORSPolicy struct {
	exact    map[string]struct{}
	wildcard []wildcardOrigin
}

// wildcardOrigin matches exactly one extra label, e.g. https://*.example.com
// matches https://acme.example.com but not https://a.b.example.com.
type wildcardOrigin struct {
	scheme string
	suffix string // ".example.com" or ".example.com:8443"
}

// NewCORSPolicy parses origins such as "https://app.example.com" and
// "https://*.example.com". An empty list allows no cross-origin calls.
func NewCORSPolicy(origins []string) (*CORSPolicy, error) {
	policy := &CORSPolicy{exact: map[string]struct{}{}}
	for _, origin := range origins {
		u, err := url.Parse(origin)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" ||
			origin != u.Scheme+"://"+u.Host {
			return nil, fmt.Errorf("origin %q must look like https://app.example.com", origin)
		}
		host, isWildcard := strings.CutPrefix(u.Host, "*.")
		if strings.Contains(host, "*") {
			return nil, fmt.Errorf("origin %q may use a wildcard only as its first label", origin)
		}
		if isWildcard {
			policy.wildcard = append(policy.wildcard, wildcardOrigin{scheme: u.Scheme, suffix: "." + strings.ToLower(host)})
		} else {
			policy.exact[strings.ToLower(origin)] = struct{}{}
		}
	}
	return policy, nil
}

func (p *CORSPolicy) allows(origin string) bool {
	origin = strings.ToLower(origin)
	if _, ok := p.exact[origin]; ok {
		return true
	}
	scheme, host, ok := strings.Cut(origin, "://")
	if !ok {
		return false
	}
	for _, w := range p.wildcard {
		label, matches := strings.CutSuffix(host, w.suffix)
		if matches && scheme == w.scheme && label != "" && !strings.ContainsAny(label, ".:/") {
			return true
		}
	}
	return false
}

// CORS answers preflight requests and marks responses readable for allowed
// origins. Requests from other origins pass through without CORS headers,
// which is what makes the browser refuse them.
func CORS(policy *CORSPolicy) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			if origin == "" {
				next.ServeHTTP(w, r)
				return
			}
			// The response depends on the origin either way: caches must know.
			w.Header().Add("Vary", "Origin")
			if !policy.allows(origin) {
				next.ServeHTTP(w, r)
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", origin)

			if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
				w.Header().Set("Access-Control-Allow-Methods", corsAllowedMethods)
				w.Header().Set("Access-Control-Allow-Headers", corsAllowedHeaders)
				w.Header().Set("Access-Control-Max-Age", corsMaxAgeSeconds)
				w.WriteHeader(http.StatusNoContent)
				return
			}
			w.Header().Set("Access-Control-Expose-Headers", corsExposedHeaders)
			next.ServeHTTP(w, r)
		})
	}
}
