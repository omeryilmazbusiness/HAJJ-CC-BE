package domain

import (
	"crypto/ecdh"
	"crypto/rand"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestEveryLanguageSaysEverything(t *testing.T) {
	for lang, said := range words {
		for key := range words[English] {
			if said[key] == "" {
				t.Errorf("%s has no words for %s", lang, key)
			}
		}
		if len(said) != len(words[English]) {
			t.Errorf("%s has %d words, English %d", lang, len(said), len(words[English]))
		}
	}
	for title, known := range problems {
		for lang := range words {
			if lang != English && known[lang] == "" {
				t.Errorf("%q is not in %s", title, lang)
			}
		}
	}
}

func TestWords(t *testing.T) {
	n := Notice{Kind: IssueNew, About: AboutIssue, What: "Lamp", WhatAR: "مصباح", Place: Place{Region: "Iraq", Camp: "9/62", Tent: 1}}
	for lang, want := range map[string]string{"tr-TR": "Lamp · Kamp 9/62, Çadır 001", "sv": "Lamp · Camp 9/62, Tent 001"} {
		if _, body := n.Words(lang); body != want {
			t.Errorf("%s: %q, want %q", lang, body, want)
		}
	}
	if _, body := n.Words("ar-SA"); !strings.HasPrefix(body, "مصباح") {
		t.Errorf("Arabic title is not used: %q", body)
	}
	n = Notice{Kind: NewsUrgent, About: AboutAnnouncement, What: "Gate 4 closed", Note: strings.Repeat("ş", 900)}
	if title, body := n.Words("en"); title != "Urgent: Gate 4 closed" || len([]rune(body)) != maxBodyLength {
		t.Errorf("%q, %d", title, len([]rune(body)))
	}
}

func TestNewDevice(t *testing.T) {
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	good := Device{ID: uuid.New(), Endpoint: "https://fcm.googleapis.com/fcm/send/abc:def", P256dh: key.PublicKey().Bytes(), Auth: make([]byte, 16), Language: "tr-TR"}
	if _, err := NewDevice(good, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, address := range []string{
		"https://web.push.apple.com/QGuQ", "https://updates.push.services.mozilla.com/wpush/v2/gA", "https://wns2-par02p.notify.windows.com/w/?token=a%2f",
	} {
		d := good
		if d.Endpoint = address; func() bool { _, err := NewDevice(d, time.Now()); return err != nil }() {
			t.Errorf("%s is refused", address)
		}
	}
	// The server calls this address, so nobody may point it anywhere else.
	for _, address := range []string{
		"", "http://fcm.googleapis.com/a", "https://localhost/a", "https://evilfcm.googleapis.com.a.example/a", "https://a.example/fcm.googleapis.com/a",
		"https://notfcm.googleapis.com/a", "https://fcm.googleapis.com@a.example/a", "https://a.example#.fcm.googleapis.com/a", "https://fcm.googleapis.com:22/a",
		"https://fcm.googleapis.com/a\nb",
	} {
		d := good
		d.Endpoint = address
		if _, err := NewDevice(d, time.Now()); err == nil {
			t.Errorf("%q is taken", address)
		}
	}
}
