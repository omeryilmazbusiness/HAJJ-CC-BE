package main

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"maps"
	"math/big"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/config"
)

const webApp = "https://app.example.com"

// --- password reset by mail ----------------------------------------------------

type passwordLetter struct{ to, subject, text, html string }

// mailbox stands in for Google's mail API.
type mailbox struct {
	*httptest.Server
	letters chan passwordLetter
	mu      sync.Mutex
	refuse  int
}

func newMailbox(t *testing.T) *mailbox {
	b := &mailbox{letters: make(chan passwordLetter, 10)}
	b.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			_, _ = w.Write([]byte(`{"access_token":"access","expires_in":3599}`))
			return
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.refuse > 0 {
			b.refuse--
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		var body struct{ Raw string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		raw, _ := base64.URLEncoding.DecodeString(body.Raw)
		m, err := mail.ReadMessage(bytes.NewReader(raw))
		if err != nil {
			t.Error(err)
			return
		}
		subject, _ := new(mime.WordDecoder).DecodeHeader(m.Header.Get("Subject"))
		_, params, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
		if err != nil {
			t.Error(err)
			return
		}
		got := passwordLetter{to: m.Header.Get("To"), subject: subject}
		for parts := multipart.NewReader(m.Body, params["boundary"]); ; {
			p, err := parts.NextPart()
			if err != nil {
				break
			}
			content, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, p))
			if err != nil {
				t.Error(err)
			}
			if strings.HasPrefix(p.Header.Get("Content-Type"), "text/html") {
				got.html = string(content)
			} else {
				got.text = string(content)
			}
		}
		b.letters <- got
		_, _ = w.Write([]byte(`{"id":"1"}`))
	}))
	t.Cleanup(b.Close)
	return b
}

func (b *mailbox) next(t *testing.T) passwordLetter {
	t.Helper()
	select {
	case l := <-b.letters:
		return l
	case <-time.After(10 * time.Second):
		t.Fatal("no mail arrived")
		return passwordLetter{}
	}
}

func TestPasswordResetByMail(t *testing.T) {
	box := newMailbox(t)
	s := newServer(t, func(cfg *config.Config) {
		cfg.Auth.PasswordResetDelivery = config.ResetDeliveryEmail
		cfg.AppBaseURL = "https://{tenant}.example.com"
		cfg.Support = config.Support{GmailClientID: "id", GmailClientSecret: "secret", GmailRefreshToken: "refresh", GmailURL: box.URL}
	})
	account, _ := s.signedInAdmin("aisha@acme.example")
	tenant := account.Slug
	forgot := func(identifier, locale string) {
		t.Helper()
		s.do("POST", "/api/v1/auth/password/forgot", request{tenant: tenant, body: map[string]any{"identifier": identifier, "locale": locale}}).want(http.StatusAccepted, "")
	}
	link := regexp.MustCompile(`https://` + tenant + `\.example\.com/reset-password#token=([\w-]+)`)

	forgot("nobody@acme.example", "en")
	// A provider that is busy for a moment is asked again.
	box.refuse = 1
	forgot(account.adminEmail, "en")
	letter := box.next(t)
	if letter.to != "<aisha@acme.example>" || letter.subject != "Choose a new password for HAJJ 360" || !strings.Contains(letter.text, "Hello Aisha Admin") {
		t.Errorf("mail: %+v", letter)
	}
	found := link.FindStringSubmatch(letter.text)
	if found == nil || !strings.Contains(letter.html, `href="`+found[0]+`"`) {
		t.Fatalf("no link in the mail:\n%s\n%s", letter.text, letter.html)
	}
	s.do("POST", "/api/v1/auth/password/reset", request{tenant: tenant, body: map[string]any{
		"token": found[1], "new_password": "a brand new password", "locale": "ar",
	}}).want(http.StatusNoContent, "")
	s.login(tenant, account.adminEmail, "a brand new password")

	told := box.next(t)
	if !strings.Contains(told.html, `dir="rtl"`) || !strings.Contains(told.subject, "تم تغيير") || link.MatchString(told.text) {
		t.Errorf("the message about the change: %+v", told)
	}
	if len(box.letters) != 0 {
		t.Error("somebody unknown got a mail")
	}
	if logged := s.logs.records(""); strings.Contains(strings.Join(slices.Collect(func(yield func(string) bool) {
		for _, r := range logged {
			raw, _ := json.Marshal(r)
			if !yield(string(raw)) {
				return
			}
		}
	}), "\n"), found[1]) {
		t.Error("the token is in the log")
	}
}

// --- sign-in with the account of the company -----------------------------------

// directory stands in for the identity provider of a company.
type directory struct {
	*httptest.Server
	t   *testing.T
	key *rsa.PrivateKey
	// claims overrides what the next ID token says.
	claims jwt.MapClaims
	asked  url.Values // of the last authorization
}

func newDirectory(t *testing.T) *directory {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	d := &directory{t: t, key: key}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": d.URL, "authorization_endpoint": d.URL + "/authorize", "token_endpoint": d.URL + "/token", "jwks_uri": d.URL + "/keys",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, _ *http.Request) {
		b64 := base64.RawURLEncoding.EncodeToString
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]any{
			"kty": "RSA", "kid": "1", "alg": "RS256", "use": "sig", "n": b64(key.N.Bytes()), "e": b64(big.NewInt(int64(key.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		refuse := func(code string) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
		}
		id, secret, ok := r.BasicAuth()
		if !ok {
			id, secret = r.FormValue("client_id"), r.FormValue("client_secret")
		}
		if id != "hajj360" || secret != "the client secret" {
			refuse("invalid_client")
			return
		}
		sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
		if r.FormValue("code") != "good" || base64.RawURLEncoding.EncodeToString(sum[:]) != d.asked.Get("code_challenge") || r.FormValue("redirect_uri") != webApp+"/sso/callback" {
			refuse("invalid_grant")
			return
		}
		claims := jwt.MapClaims{"iss": d.URL, "aud": "hajj360", "iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(), "nonce": d.asked.Get("nonce")}
		maps.Copy(claims, d.claims)
		token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
		token.Header["kid"] = "1"
		signed, err := token.SignedString(key)
		if err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "x", "token_type": "Bearer", "id_token": signed})
	})
	d.Server = httptest.NewServer(mux)
	t.Cleanup(d.Close)
	return d
}

func (d *directory) says(subject, email string, more ...any) {
	d.claims = jwt.MapClaims{"sub": subject, "email": email, "email_verified": true}
	for i := 0; i+1 < len(more); i += 2 {
		d.claims[more[i].(string)] = more[i+1]
	}
}

func TestCompanySignIn(t *testing.T) {
	idp := newDirectory(t)
	s := newServer(t, func(cfg *config.Config) {
		cfg.AppBaseURL, cfg.SecretsKey, cfg.SSOAllowInsecure = webApp, strings.Repeat("k", config.MinSecretsKeyLength), true
	})
	account, _ := s.signedInAdmin("aisha@acme.example")
	tenant, admin := account.Slug, s.login(account.Slug, "aisha@acme.example", ownPassword).AccessToken
	call := func(method, path, bearer string, body any) response {
		t.Helper()
		return s.do(method, "/api/v1"+path, request{tenant: tenant, bearer: bearer, body: body})
	}

	// Two people: the GPM still has the first password, the other has no role
	// over the whole company.
	var roles struct {
		Items []struct{ ID, Name string }
	}
	call("GET", "/roles", admin, nil).want(http.StatusOK, "").decode(&roles)
	hire := func(name, email, role string) (id, password string) {
		t.Helper()
		var roleID string
		for _, r := range roles.Items {
			if r.Name == role {
				roleID = r.ID
			}
		}
		var out struct {
			User struct{ ID string }
			ID   string `json:"id"`
			TP   string `json:"temporary_password"`
		}
		call("POST", "/users", admin, map[string]any{"full_name": name, "email": email, "assignments": []any{map[string]any{"role_id": roleID}}}).want(http.StatusCreated, "").decode(&out)
		return out.ID + out.User.ID, out.TP
	}
	call("POST", "/roles", admin, map[string]any{"name": "Reader", "description": "Reads.", "level": 50, "scope_type": "company", "permissions": []string{"task.read.subtree"}}).want(http.StatusCreated, "")
	call("GET", "/roles", admin, nil).want(http.StatusOK, "").decode(&roles)
	gpmID, temporary := hire("Omar GPM", "omar@acme.example", "GPM")

	// --- setting it up
	options := func() (out struct {
		PasswordReset bool    `json:"password_reset"`
		Provider      *string `json:"sso_provider"`
	}) {
		t.Helper()
		call("GET", "/auth/options", "", nil).want(http.StatusOK, "").decode(&out)
		return out
	}
	if o := options(); o.Provider != nil || o.PasswordReset {
		t.Errorf("options before anything is set up: %+v", o)
	}
	call("POST", "/auth/sso/start", "", map[string]any{}).want(http.StatusNotFound, "sso_disabled")
	call("GET", "/company/sso", "", nil).want(http.StatusUnauthorized, "invalid_token")

	settings := func(change ...any) map[string]any {
		m := map[string]any{"provider": "oidc", "issuer": idp.URL, "client_id": "hajj360", "client_secret": "the client secret", "domains": []string{"acme.example"}, "enabled": true}
		for i := 0; i+1 < len(change); i += 2 {
			m[change[i].(string)] = change[i+1]
		}
		return m
	}
	call("PUT", "/company/sso", admin, settings("client_secret", "")).want(http.StatusBadRequest, "sso_invalid")
	call("PUT", "/company/sso", admin, settings("client_secret", "wrong")).want(http.StatusBadRequest, "sso_client_refused")
	call("PUT", "/company/sso", admin, settings("issuer", idp.URL+"/nothing")).want(http.StatusBadRequest, "sso_provider_unreachable")
	if saved := call("PUT", "/company/sso", admin, settings()).want(http.StatusOK, ""); bytes.Contains(saved.body, []byte("the client secret")) {
		t.Error("the secret came back")
	}
	// The stored secret serves the same client, and is not sent anywhere else.
	call("PUT", "/company/sso", admin, settings("client_secret", "", "domains", []string{"acme.example", "acme.sa"})).want(http.StatusOK, "")
	call("PUT", "/company/sso", admin, settings("client_secret", "", "issuer", idp.URL+"/")).want(http.StatusBadRequest, "sso_invalid")
	var view struct {
		Available   bool
		RedirectURI string   `json:"redirect_uri"`
		HasSecret   bool     `json:"has_secret"`
		Domains     []string `json:"domains"`
	}
	call("GET", "/company/sso", admin, nil).want(http.StatusOK, "").decode(&view)
	if !view.Available || view.RedirectURI != webApp+"/sso/callback" || !view.HasSecret || len(view.Domains) != 2 {
		t.Errorf("settings: %+v", view)
	}
	if o := options(); o.Provider == nil || *o.Provider != "oidc" {
		t.Errorf("options: %+v", o)
	}

	// --- signing in
	type start struct {
		URL   string `json:"authorization_url"`
		State string `json:"state"`
		Token string `json:"token"`
	}
	begin := func() (st start) {
		t.Helper()
		call("POST", "/auth/sso/start", "", map[string]any{"remember_device": true}).want(http.StatusOK, "").decode(&st)
		u, err := url.Parse(st.URL)
		if err != nil {
			t.Fatal(err)
		}
		idp.asked = u.Query()
		if idp.asked.Get("state") != st.State || idp.asked.Get("code_challenge_method") != "S256" || strings.Contains(st.URL, st.Token) {
			t.Fatalf("authorization address: %s", st.URL)
		}
		return st
	}
	end := func(st start, code string) response {
		t.Helper()
		return call("POST", "/auth/sso/finish", "", map[string]any{"token": st.Token, "state": st.State, "code": code})
	}
	signIn := func() response { t.Helper(); return end(begin(), "good") }

	idp.says("omar-1", "Omar@acme.example")
	st := begin()
	var session tokens
	end(st, "good").want(http.StatusOK, "").decode(&session)
	if session.PasswordChangeRequired {
		t.Error("a password is asked for")
	}
	call("GET", "/roles", session.AccessToken, nil).want(http.StatusOK, "")
	end(st, "good").want(http.StatusUnauthorized, "sso_failed")
	// The first password, which somebody else has seen, is worthless now.
	call("POST", "/auth/login", "", map[string]any{"identifier": "omar@acme.example", "password": temporary}).want(http.StatusUnauthorized, "invalid_credentials")
	if trail := actions(s.auditTrail(account.ID)); !slices.Contains(trail, "auth.sso_linked") || !slices.Contains(trail, "company.sso_changed") {
		t.Errorf("audit: %v", trail)
	}

	// --- what must not work
	end(begin(), "bad").want(http.StatusUnauthorized, "sso_failed")
	other := begin()
	other.State = "another"
	end(other, "good").want(http.StatusUnauthorized, "sso_failed")
	for name, wrong := range map[string][]any{
		"a token for another client":  {"aud", "somebody"},
		"a token of another sign-in":  {"nonce", "old"},
		"a token of another provider": {"iss", "https://evil.example"},
		"a token that has run out":    {"exp", time.Now().Add(-time.Hour).Unix()},
	} {
		idp.says("omar-1", "omar@acme.example", wrong...)
		if res := signIn(); res.status != http.StatusUnauthorized {
			t.Errorf("%s: %d", name, res.status)
		}
	}
	for name, person := range map[string][]any{
		"an address nobody has verified": {"omar-1", "omar@acme.example", "email_verified", false},
		"another company":                {"x", "omar@other.example"},
		"no account here":                {"x", "nobody@acme.example"},
		// The address was given to somebody else at the provider.
		"another person with the address": {"omar-2", "omar@acme.example"},
	} {
		idp.says(person[0].(string), person[1].(string), person[2:]...)
		if res := signIn(); res.status != http.StatusForbidden || !bytes.Contains(res.body, []byte("sso_account_unknown")) {
			t.Errorf("%s: %d %s", name, res.status, res.body)
		}
	}
	idp.says("aisha-1", "aisha@acme.example")
	signIn().want(http.StatusForbidden, "sso_admin_refused")

	// --- afterwards
	// The account stays the same when the address at the provider changes.
	idp.says("omar-1", "omar.new@acme.sa")
	signIn().want(http.StatusOK, "")
	// A password reset by the manager frees the account for a new link.
	call("POST", "/users/"+gpmID+"/password-reset", admin, nil).want(http.StatusOK, "")
	idp.says("omar-2", "omar@acme.example")
	signIn().want(http.StatusOK, "")
	call("POST", "/users/"+gpmID+"/disable", admin, nil).want(http.StatusOK, "")
	signIn().want(http.StatusForbidden, "sso_account_unknown")
	call("POST", "/users/"+gpmID+"/enable", admin, nil).want(http.StatusOK, "")

	// A GPM manages the settings, others do not see them; and it can be
	// switched off while the provider is down.
	signIn().want(http.StatusOK, "").decode(&session)
	call("GET", "/company/sso", session.AccessToken, nil).want(http.StatusOK, "")
	_, first := hire("Nora Reader", "nora@acme.example", "Reader")
	reader := s.login(tenant, "nora@acme.example", first)
	call("POST", "/auth/password/change", reader.AccessToken, map[string]any{"current_password": first, "new_password": ownPassword}).want(http.StatusNoContent, "")
	call("GET", "/company/sso", s.login(tenant, "nora@acme.example", ownPassword).AccessToken, nil).want(http.StatusForbidden, "")
	waiting := begin()
	idp.Close()
	call("PUT", "/company/sso", session.AccessToken, settings("client_secret", "", "enabled", false)).want(http.StatusOK, "")
	end(waiting, "good").want(http.StatusNotFound, "sso_disabled")
	if o := options(); o.Provider != nil {
		t.Errorf("options after it was switched off: %+v", o)
	}
}

func TestCompanySignInNeedsAKeyForSecrets(t *testing.T) {
	s := newServer(t, func(cfg *config.Config) { cfg.AppBaseURL = webApp })
	account, _ := s.signedInAdmin("aisha@acme.example")
	admin := s.login(account.Slug, "aisha@acme.example", ownPassword).AccessToken
	s.do("PUT", "/api/v1/company/sso", request{tenant: account.Slug, bearer: admin, body: map[string]any{
		"provider": "google", "client_id": "x", "client_secret": "x", "domains": []string{"acme.example"}, "enabled": true,
	}}).want(http.StatusServiceUnavailable, "sso_unavailable")
}
