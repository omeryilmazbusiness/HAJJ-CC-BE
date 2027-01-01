package webpush

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/notify/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/notify/domain"
)

func bin(t *testing.T, s string) []byte {
	t.Helper()
	b, err := b64.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The example of RFC 8291, appendix A.
func TestSealAsInTheStandard(t *testing.T) {
	key, err := ecdh.P256().NewPrivateKey(bin(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := sealWith(key, bin(t, "DGv6ra1nlYgDCS1FRnbzlw"), []byte("When I grow up, I want to be a watermelon"),
		bin(t, "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"),
		bin(t, "BTBZMqHH6r4Tts7J_aSIgg"))
	if err != nil {
		t.Fatal(err)
	}
	want := "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	if b64.EncodeToString(got) != want {
		t.Errorf("got  %s\nwant %s", b64.EncodeToString(got), want)
	}
}

type answers struct {
	status int
	seen   []*http.Request
}

func (a *answers) RoundTrip(r *http.Request) (*http.Response, error) {
	a.seen = append(a.seen, r)
	return &http.Response{StatusCode: a.status, Body: io.NopCloser(strings.NewReader("why")), Header: http.Header{}, Request: r}, nil
}

func TestSend(t *testing.T) {
	keys, err := KeysFrom("a secret")
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := KeysFrom("a secret"); again.Public() != keys.Public() || len(bin(t, keys.Public())) != 65 {
		t.Fatal("the same secret has to give the same key")
	}
	if other, _ := KeysFrom("another"); other.Public() == keys.Public() {
		t.Fatal("another secret gave the same key")
	}
	phone, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	m := domain.Message{Title: "Yeni sorun", Device: domain.Device{
		Endpoint: "https://web.push.apple.com/abc", P256dh: phone.PublicKey().Bytes(), Auth: make([]byte, 16), Language: "tr",
	}}
	for status, want := range map[int]error{201: nil, 410: app.ErrGone, 404: app.ErrGone, 400: app.ErrRefused, 403: app.ErrRefused} {
		if err := New(keys, "https://a.example", &answers{status: status}, time.Now).Send(context.Background(), m); !errors.Is(err, want) {
			t.Errorf("%d: %v", status, err)
		}
	}
	busy := New(keys, "https://a.example", &answers{status: 503}, time.Now).Send(context.Background(), m)
	if busy == nil || errors.Is(busy, app.ErrGone) || errors.Is(busy, app.ErrRefused) || strings.Contains(busy.Error(), "abc") {
		t.Errorf("busy service: %v", busy)
	}

	service := &answers{status: 201}
	client := New(keys, "https://a.example", service, func() time.Time { return now })
	for range 2 {
		if err := client.Send(context.Background(), m); err != nil {
			t.Fatal(err)
		}
	}
	first, second := service.seen[0].Header.Get("Authorization"), service.seen[1].Header.Get("Authorization")
	if first != second {
		t.Error("signed again for the next message")
	}
	token, rest, _ := strings.Cut(strings.TrimPrefix(first, "vapid t="), ", k=")
	if rest != keys.Public() {
		t.Errorf("key %q", rest)
	}
	claims := jwt.MapClaims{}
	if _, err := jwt.ParseWithClaims(token, claims, func(*jwt.Token) (any, error) { return &keys.private.PublicKey, nil },
		jwt.WithValidMethods([]string{"ES256"}), jwt.WithAudience("https://web.push.apple.com")); err != nil {
		t.Error(err)
	}
	if claims["sub"] != "https://a.example" || service.seen[0].Header.Get("TTL") == "" {
		t.Errorf("claims %v", claims)
	}
}
