package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/config"
)

func TestSupportMessageReachesTheInbox(t *testing.T) {
	type sent struct {
		key, auth string
		mail      map[string]string
	}
	var got []sent
	broken := false
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if broken {
			http.Error(w, "provider detail", http.StatusForbidden)
			return
		}
		s := sent{key: r.Header.Get("Idempotency-Key"), auth: r.Header.Get("Authorization")}
		_ = json.NewDecoder(r.Body).Decode(&s.mail)
		got = append(got, s)
		_, _ = w.Write([]byte(`{"id":"1"}`))
	}))
	defer provider.Close()

	s := newServer(t, func(cfg *config.Config) {
		cfg.Support = config.Support{To: "inbox@example.com", From: "App <app@example.com>", ResendAPIKey: "key", ResendURL: provider.URL}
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
	if m.auth != "Bearer key" || !strings.HasSuffix(m.key, id) || !strings.Contains(m.key, account.Admin.ID.String()) {
		t.Errorf("headers: %+v", m)
	}
	if m.mail["to"] != "inbox@example.com" || m.mail["reply_to"] != "aisha@acme.example" || m.mail["subject"] != "HAJJ 360 Destek | Sorun: The map is empty" {
		t.Errorf("mail: %v", m.mail)
	}
	for _, want := range []string{"The map\nis empty\n", "Gönderen: Aisha Admin", "Şirket: End-to-end", "Ekran: Camps Bcc: x\n"} {
		if !strings.Contains(m.mail["text"], want) {
			t.Errorf("the mail lacks %q:\n%s", want, m.mail["text"])
		}
	}

	// A provider failure is said, without its details.
	broken = true
	res := send(session.AccessToken, valid).want(http.StatusServiceUnavailable, "support_unavailable")
	if strings.Contains(string(res.body), "provider detail") {
		t.Errorf("provider details reach the client: %s", res.body)
	}
	broken = false
	for range 2 {
		send(session.AccessToken, valid).want(http.StatusNoContent, "")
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
