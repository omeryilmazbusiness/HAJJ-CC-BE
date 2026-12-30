// Package pow asks a sender for a proof of work: a small sum that a phone does
// unnoticed, and that costs whoever sends by the thousand. It needs no service
// besides this one and keeps nothing: the challenge carries its own signature.
package pow

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"math/bits"
	"strings"
	"time"
)

const (
	// Parts is how many sums make one proof. Several small ones take about the
	// same time on every try; a single large one is sometimes over at once and
	// sometimes takes five times as long.
	Parts = 8
	// Bits is how many zero bits each hash starts with when nothing is going
	// on: 65,000 hashes for a proof, well under a second on an old phone.
	Bits = 13
	// MaxExtraBits doubles the work four times at most: some seconds.
	MaxExtraBits = 4
	// TTL is how long a challenge can be answered.
	TTL = 10 * time.Minute

	nonceLength = 8 // hex digits
	saltLength  = 16
	bodyLength  = saltLength + 8 + 1 // salt, expiry, bits
	// maxProofLength is far above a real proof.
	maxProofLength = 256
)

// ErrInvalid is returned for a proof that is missing, wrong or too late.
var ErrInvalid = errors.New("pow: invalid proof")

var b64 = base64.RawURLEncoding

// Keeper issues challenges and checks their proofs.
type Keeper struct {
	key []byte
	now func() time.Time
}

// New derives a key of its own from the secret, so that a signature here is
// worth nothing elsewhere.
func New(secret string, now func() time.Time) *Keeper {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("hajjcc qr proof of work v1"))
	return &Keeper{key: mac.Sum(nil), now: now}
}

// Challenge returns what has to be solved for the subject, with extra bits when
// there is reason to slow senders down.
func (k *Keeper) Challenge(subject string, extra int) (string, error) {
	body := make([]byte, bodyLength)
	if _, err := rand.Read(body[:saltLength]); err != nil {
		return "", err
	}
	binary.BigEndian.PutUint64(body[saltLength:], uint64(k.now().Add(TTL).Unix()))
	body[bodyLength-1] = byte(Bits + min(max(extra, 0), MaxExtraBits))
	return b64.EncodeToString(body) + "." + b64.EncodeToString(k.sign(body, subject)), nil
}

// Check accepts "challenge.nonces", where nonces are Parts times eight lowercase
// hex digits. The id it returns is the same for every proof of one challenge:
// the caller remembers it for TTL, so that each challenge counts once.
func (k *Keeper) Check(subject, proof string) (id string, err error) {
	if len(proof) > maxProofLength {
		return "", ErrInvalid
	}
	parts := strings.Split(proof, ".")
	if len(parts) != 3 || len(parts[2]) != Parts*nonceLength {
		return "", ErrInvalid
	}
	body, err := b64.DecodeString(parts[0])
	if err != nil || len(body) != bodyLength {
		return "", ErrInvalid
	}
	sum, err := b64.DecodeString(parts[1])
	if err != nil || !hmac.Equal(sum, k.sign(body, subject)) {
		return "", ErrInvalid
	}
	if int64(binary.BigEndian.Uint64(body[saltLength:])) < k.now().Unix() {
		return "", ErrInvalid
	}
	// Hash the text as signed: another spelling of the same bytes is no new challenge.
	text := b64.EncodeToString(body)
	for i := range Parts {
		if !solves(text, i, parts[2][i*nonceLength:(i+1)*nonceLength], int(body[bodyLength-1])) {
			return "", ErrInvalid
		}
	}
	return b64.EncodeToString(body[:saltLength]), nil
}

// solves says whether SHA-256 of "body.partnonce" starts with enough zero bits.
func solves(body string, part int, nonce string, zeros int) bool {
	sum := sha256.Sum256([]byte(body + "." + string(rune('0'+part)) + nonce))
	return bits.LeadingZeros32(binary.BigEndian.Uint32(sum[:4])) >= zeros
}

func (k *Keeper) sign(body []byte, subject string) []byte {
	mac := hmac.New(sha256.New, k.key)
	mac.Write(body)
	mac.Write([]byte(subject))
	return mac.Sum(nil)[:16]
}

// Solve does the work of a sender. For tests and tools.
func Solve(challenge string) string {
	body, _, _ := strings.Cut(challenge, ".")
	raw, err := b64.DecodeString(body)
	if err != nil || len(raw) != bodyLength {
		return ""
	}
	out := challenge + "."
	for i := range Parts {
		for n := uint32(0); ; n++ {
			if nonce := hex8(n); solves(body, i, nonce, int(raw[bodyLength-1])) {
				out += nonce
				break
			}
		}
	}
	return out
}

func hex8(n uint32) string {
	const digits = "0123456789abcdef"
	var b [nonceLength]byte
	for i := nonceLength - 1; i >= 0; i-- {
		b[i] = digits[n&15]
		n >>= 4
	}
	return string(b[:])
}
