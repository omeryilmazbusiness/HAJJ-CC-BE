package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/config"
)

func TestSupportMessageReachesTheInbox(t *testing.T) {
	type sent struct {
		header mail.Header
		text   string
	}
	var got []sent
	broken, tokens := false, 0
	google := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			tokens++
			if r.FormValue("grant_type") != "refresh_token" || r.FormValue("refresh_token") != "refresh" || r.FormValue("client_secret") != "secret" {
				t.Errorf("token request: %v", r.Form)
			}
			_, _ = w.Write([]byte(`{"access_token":"access","expires_in":3599}`))
			return
		}
		if broken || r.Header.Get("Authorization") != "Bearer access" {
			http.Error(w, "provider detail", http.StatusForbidden)
			return
		}
		var body struct{ Raw string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		raw, err := base64.URLEncoding.DecodeString(body.Raw)
		if err != nil {
			t.Error(err)
		}
		m, err := mail.ReadMessage(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		text, _ := io.ReadAll(base64.NewDecoder(base64.StdEncoding, m.Body))
		got = append(got, sent{m.Header, string(text)})
		_, _ = w.Write([]byte(`{"id":"1"}`))
	}))
	defer google.Close()

	s := newServer(t, func(cfg *config.Config) {
		cfg.Support = config.Support{To: "inbox@example.com", GmailClientID: "id", GmailClientSecret: "secret", GmailRefreshToken: "refresh", GmailURL: google.URL}
	})
	account, session := s.signedInAdmin("aisha@acme.example")
	id := uuid.NewString()
	send := func(bearer string, body map[string]any) response {
		t.Helper()
		return s.do("POST", "/api/v1/support/messages", request{tenant: account.Slug, bearer: bearer, body: body})
	}
	valid := map[string]any{"id": id, "topic": "problem", "message": " The map\nis empty ", "screen": "Camps\r\nBcc: x"}

	send("", valid).want(http.StatusUnauthorized, "invalid_token")
	send(session.AccessToken, map[string]any{"topic": "other", "message": "hi"}).want(http.StatusBadRequest, "support_message_invalid")
	if len(got) != 0 {
		t.Fatalf("a refused message was mailed: %v", got)
	}

	send(session.AccessToken, valid).want(http.StatusNoContent, "")
	if len(got) != 1 {
		t.Fatalf("%d mails, want 1", len(got))
	}
	m := got[0]
	subject, _ := new(mime.WordDecoder).DecodeHeader(m.header.Get("Subject"))
	if m.header.Get("To") != "<inbox@example.com>" || m.header.Get("Reply-To") != "<aisha@acme.example>" || subject != "HAJJ 360 Destek | Sorun: The map is empty" {
		t.Errorf("mail: %v, subject %q", m.header, subject)
	}
	if m.header.Get("Bcc") != "" {
		t.Error("the message added a header")
	}
	for _, want := range []string{"The map\nis empty\n", "Gönderen: Aisha Admin", "Şirket: End-to-end", "Ekran: Camps Bcc: x\n"} {
		if !strings.Contains(m.text, want) {
			t.Errorf("the mail lacks %q:\n%s", want, m.text)
		}
	}

	// The answer was lost and the client tries again: one mail, not two.
	send(session.AccessToken, valid).want(http.StatusNoContent, "")
	if len(got) != 1 {
		t.Errorf("a repeated message was mailed again")
	}

	// A provider failure is said, without its details, and can be repeated.
	broken = true
	valid["id"] = uuid.NewString()
	res := send(session.AccessToken, valid).want(http.StatusServiceUnavailable, "support_unavailable")
	if strings.Contains(string(res.body), "provider detail") {
		t.Errorf("provider details reach the client: %s", res.body)
	}
	broken = false
	send(session.AccessToken, valid).want(http.StatusNoContent, "")
	if len(got) != 2 || tokens != 1 {
		t.Errorf("%d mails with %d tokens, want 2 with 1", len(got), tokens)
	}
	send(session.AccessToken, valid).want(http.StatusTooManyRequests, "rate_limited")
}

func TestSupportWithoutMailConfiguration(t *testing.T) {
	s := newServer(t, nil)
	account, session := s.signedInAdmin("aisha@acme.example")
	s.do("POST", "/api/v1/support/messages", request{tenant: account.Slug, bearer: session.AccessToken, body: map[string]any{
		"id": uuid.NewString(), "topic": "idea", "message": "A longer list",
	}}).want(http.StatusServiceUnavailable, "support_unavailable")
}
