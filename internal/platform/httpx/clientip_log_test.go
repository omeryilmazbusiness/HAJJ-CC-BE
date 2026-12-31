package httpx

import (
	"bytes"
	"log/slog"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestResolverSaysOnceWhatTheLimitsSee(t *testing.T) {
	for name, c := range map[string]struct {
		trusted []netip.Prefix
		want    string
	}{
		"proxy trusted":     {[]netip.Prefix{netip.MustParsePrefix("100.64.0.0/10")}, "limits see the client"},
		"proxy not trusted": {nil, "limits see only the proxy"},
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			ips := NewClientIPResolver(c.trusted).WithLog(slog.New(slog.NewTextHandler(&out, nil)))
			direct := httptest.NewRequest("GET", "/", nil)
			direct.RemoteAddr = "100.64.0.9:1"
			ips.Resolve(direct)
			if out.Len() != 0 {
				t.Fatalf("a request without a proxy header was reported: %s", out.String())
			}
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = "100.64.0.9:1"
			r.Header.Set("X-Forwarded-For", "8.8.4.4")
			ips.Resolve(r)
			ips.Resolve(r)
			if got := out.String(); strings.Count(got, "\n") != 1 || !strings.Contains(got, c.want) || strings.Contains(got, "8.8.4.4") {
				t.Fatalf("got %q", got)
			}
		})
	}
}
