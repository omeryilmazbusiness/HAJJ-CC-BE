package pow

import (
	"strings"
	"testing"
	"time"
)

func TestProof(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	k := New("secret", func() time.Time { return now })
	challenge, err := k.Challenge("sticker", 0)
	if err != nil {
		t.Fatal(err)
	}
	proof := Solve(challenge)
	id, err := k.Check("sticker", proof)
	if err != nil || id == "" {
		t.Fatalf("Check = %q, %v", id, err)
	}
	if again, err := k.Check("sticker", proof); err != nil || again != id {
		t.Errorf("the same proof has id %q, %v; want %q", again, err, id)
	}
	// The last letter of the body carries two unused bits: another spelling of the same bytes.
	body, rest, _ := strings.Cut(proof, ".")
	if last := body[len(body)-1]; last < 'z' {
		if other, err := k.Check("sticker", body[:len(body)-1]+string(last+1)+"."+rest); err == nil && other != id {
			t.Errorf("another spelling counts as a new challenge")
		}
	}

	for name, bad := range map[string]string{
		"empty": "", "the challenge alone": challenge, "no work": challenge + "." + strings.Repeat("0", Parts*nonceLength),
		"changed": "A" + proof[1:], "too long": proof + strings.Repeat("0", maxProofLength),
	} {
		if bad == proof {
			continue
		}
		if _, err := k.Check("sticker", bad); err == nil {
			t.Errorf("%s passes", name)
		}
	}
	if _, err := k.Check("another sticker", proof); err == nil {
		t.Error("a proof for one sticker passes for another")
	}
	if _, err := New("other", k.now).Check("sticker", proof); err == nil {
		t.Error("a proof signed by somebody else passes")
	}
	now = now.Add(TTL + time.Second)
	if _, err := k.Check("sticker", proof); err == nil {
		t.Error("a late proof passes")
	}
}

func TestExtraWorkIsBounded(t *testing.T) {
	k := New("secret", time.Now)
	for extra, want := range map[int]byte{-1: Bits, 0: Bits, 2: Bits + 2, 99: Bits + MaxExtraBits} {
		c, _ := k.Challenge("s", extra)
		body, _, _ := strings.Cut(c, ".")
		raw, _ := b64.DecodeString(body)
		if raw[bodyLength-1] != want {
			t.Errorf("extra %d asks for %d bits, want %d", extra, raw[bodyLength-1], want)
		}
	}
}
