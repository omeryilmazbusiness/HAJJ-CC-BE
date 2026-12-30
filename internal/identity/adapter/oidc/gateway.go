// Package oidc talks to the identity providers of companies: Microsoft Entra
// ID, Google Workspace and anything else that speaks OpenID Connect.
package oidc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"

	gooidc "github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/domain"
)

const (
	timeout = 8 * time.Second
	// maxAnswer bounds what a provider can make this process read.
	maxAnswer = 1 << 20
	// discoveredFor is how long the addresses of a provider are remembered.
	// Its signing keys are fetched again whenever an unknown one appears.
	discoveredFor = time.Hour
	maxDiscovered = 500
)

// Gateway implements the identity module's SSOGateway port.
type Gateway struct {
	http     *http.Client
	insecure bool
	now      func() time.Time

	mu    sync.Mutex
	known map[string]discovered
}

type discovered struct {
	provider *gooidc.Provider
	at       time.Time
}

// New returns a gateway. The address of a provider is entered by a customer,
// so unless insecure is set (tests), only public addresses are called and
// only over TLS.
func New(insecure bool, now func() time.Time) *Gateway {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	if !insecure {
		// Checked on the resolved address, right before connecting: a name
		// that points inside the network does not help.
		dialer.Control = func(_, address string, _ syscall.RawConn) error {
			at, err := netip.ParseAddrPort(address)
			if err != nil || !public(at.Addr()) {
				return errors.New("oidc: the address is not public")
			}
			return nil
		}
	}
	return &Gateway{insecure: insecure, now: now, known: map[string]discovered{}, http: &http.Client{
		Timeout: timeout,
		Transport: bounded{insecure: insecure, next: &http.Transport{
			DialContext: dialer.DialContext, TLSHandshakeTimeout: 5 * time.Second, MaxIdleConns: 20, IdleConnTimeout: time.Minute, ForceAttemptHTTP2: true,
		}},
	}}
}

// notPublic lists what netip does not already classify.
var notPublic = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("2002::/16"),
}

func public(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsGlobalUnicast() || a.IsPrivate() {
		return false
	}
	for _, p := range notPublic {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

// bounded refuses plain HTTP, also after a redirect, and cuts long answers.
type bounded struct {
	next     http.RoundTripper
	insecure bool
}

func (b bounded) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" && !b.insecure {
		return nil, errors.New("oidc: the address does not use TLS")
	}
	res, err := b.next.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	res.Body = struct {
		io.Reader
		io.Closer
	}{io.LimitReader(res.Body, maxAnswer), res.Body}
	return res, nil
}

func (g *Gateway) discover(ctx context.Context, issuer string, fresh bool) (*gooidc.Provider, error) {
	g.mu.Lock()
	k, ok := g.known[issuer]
	g.mu.Unlock()
	if ok && !fresh && g.now().Sub(k.at) < discoveredFor {
		return k.provider, nil
	}
	p, err := gooidc.NewProvider(gooidc.ClientContext(ctx, g.http), issuer)
	if err != nil {
		return nil, err
	}
	// The browser is sent to the first of these.
	for _, address := range []string{p.Endpoint().AuthURL, p.Endpoint().TokenURL} {
		if u, err := url.Parse(address); err != nil || u.Host == "" || (u.Scheme != "https" && (!g.insecure || u.Scheme != "http")) {
			return nil, fmt.Errorf("oidc: the provider names an unusable address %q", address)
		}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.known) >= maxDiscovered {
		clear(g.known)
	}
	g.known[issuer] = discovered{p, g.now()}
	return p, nil
}

func config(p *gooidc.Provider, c app.SSOClient) *oauth2.Config {
	return &oauth2.Config{
		ClientID: c.ClientID, ClientSecret: c.Secret, Endpoint: p.Endpoint(), RedirectURL: c.RedirectURI,
		Scopes: []string{gooidc.ScopeOpenID, "email", "profile"},
	}
}

// Check asks the provider who it is and then offers it a code that cannot be
// right. A provider that knows the client complains about the code, one that
// does not complains about the client.
func (g *Gateway) Check(ctx context.Context, c app.SSOClient) error {
	p, err := g.discover(ctx, c.Issuer, true)
	if err != nil {
		return domain.ErrSSOUnreachable.Wrap(err)
	}
	_, err = config(p, c).Exchange(gooidc.ClientContext(ctx, g.http), "connection-check", oauth2.VerifierOption(oauth2.GenerateVerifier()))
	var refused *oauth2.RetrieveError
	if errors.As(err, &refused) && (refused.ErrorCode == "invalid_client" || refused.ErrorCode == "unauthorized_client") {
		return domain.ErrSSOClientRefused.Wrap(err)
	}
	return nil
}

func (g *Gateway) AuthorizationURL(ctx context.Context, c app.SSOClient, a app.SSOAuthorization) (string, error) {
	p, err := g.discover(ctx, c.Issuer, false)
	if err != nil {
		return "", err
	}
	options := []oauth2.AuthCodeOption{
		gooidc.Nonce(a.Nonce), oauth2.S256ChallengeOption(a.Verifier),
		// On a shared computer the person must see whose account is used.
		oauth2.SetAuthURLParam("prompt", "select_account"),
	}
	if strings.HasPrefix(c.Issuer, "https://accounts.google.com") {
		options = append(options, oauth2.SetAuthURLParam("hd", a.Domain))
	}
	return config(p, c).AuthCodeURL(a.State, options...), nil
}

func (g *Gateway) Exchange(ctx context.Context, c app.SSOClient, a app.SSOAuthorization, code string) (domain.SSOClaims, error) {
	p, err := g.discover(ctx, c.Issuer, false)
	if err != nil {
		return domain.SSOClaims{}, err
	}
	ctx = gooidc.ClientContext(ctx, g.http)
	token, err := config(p, c).Exchange(ctx, code, oauth2.VerifierOption(a.Verifier))
	if err != nil {
		return domain.SSOClaims{}, err
	}
	raw, _ := token.Extra("id_token").(string)
	if raw == "" {
		return domain.SSOClaims{}, errors.New("oidc: the answer holds no ID token")
	}
	// Signature, issuer, audience and expiry.
	id, err := p.VerifierContext(ctx, &gooidc.Config{ClientID: c.ClientID, Now: g.now}).Verify(ctx, raw)
	if err != nil {
		return domain.SSOClaims{}, err
	}
	if id.Nonce != a.Nonce || a.Nonce == "" {
		return domain.SSOClaims{}, errors.New("oidc: the ID token belongs to another sign-in")
	}
	var claims struct {
		Email    string `json:"email"`
		Verified any    `json:"email_verified"`
		Username string `json:"preferred_username"`
		Hosted   string `json:"hd"`
	}
	if err := id.Claims(&claims); err != nil {
		return domain.SSOClaims{}, err
	}
	out := domain.SSOClaims{Subject: id.Subject, Email: claims.Email, Username: claims.Username, HostedDomain: claims.Hosted}
	// Some providers send the word instead of the value.
	switch v := claims.Verified.(type) {
	case bool:
		out.EmailVerified = &v
	case string:
		yes := v == "true"
		out.EmailVerified = &yes
	}
	return out, nil
}
