package secretbox

import (
	"bytes"
	"strings"
	"testing"
)

func TestSealedValuesOpenOnlyForTheirOwnerAndKey(t *testing.T) {
	box, err := New(strings.Repeat("k", MinKeyLength))
	if err != nil {
		t.Fatal(err)
	}
	other, _ := New(strings.Repeat("x", MinKeyLength))
	sealed, err := box.Seal("client secret", "acme")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("client")) {
		t.Error("the value is readable")
	}
	if got, err := box.Open(sealed, "acme"); err != nil || got != "client secret" {
		t.Errorf("open: %q, %v", got, err)
	}
	if _, err := box.Open(sealed, "globex"); err == nil {
		t.Error("another owner opened it")
	}
	if _, err := other.Open(sealed, "acme"); err == nil {
		t.Error("another key opened it")
	}
	if _, err := box.Open([]byte("short"), "acme"); err == nil {
		t.Error("rubbish was opened")
	}
	if _, err := New("short"); err == nil {
		t.Error("a short key was accepted")
	}
}
