// Package argon2id hashes passwords with Argon2id, the algorithm OWASP
// recommends for password storage.
package argon2id

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"runtime"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Params is the cost of one hash.
type Params struct {
	MemoryKiB   uint32
	Iterations  uint32
	Parallelism uint8
}

// DefaultParams is OWASP's baseline: 19 MiB of memory, two passes, one lane.
var DefaultParams = Params{MemoryKiB: 19 * 1024, Iterations: 2, Parallelism: 1}

const (
	saltLength = 16
	keyLength  = 32

	// Upper bounds for the parameters read back from a stored hash, so that
	// a corrupted row cannot ask for unbounded memory or time.
	maxMemoryKiB  = 1 << 20
	maxIterations = 16
)

var errMalformedHash = errors.New("argon2id: malformed password hash")

// Hasher implements the identity module's PasswordHasher port.
type Hasher struct {
	params Params
	// slots bounds how many hashes run at once. Each one holds MemoryKiB of
	// memory for its whole duration; without a bound, a burst of sign-ins
	// could exhaust the process.
	slots chan struct{}
}

// New returns a Hasher that creates hashes with params and runs at most as
// many at once as there are CPUs.
func New(params Params) *Hasher {
	return &Hasher{params: params, slots: make(chan struct{}, max(runtime.GOMAXPROCS(0), 2))}
}

// Hash returns a self-describing hash in the PHC string format:
// $argon2id$v=19$m=19456,t=2,p=1$<salt>$<key>
func (h *Hasher) Hash(password string) (string, error) {
	salt := make([]byte, saltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("argon2id: generate salt: %w", err)
	}
	key := h.derive(password, salt, h.params, keyLength)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, h.params.MemoryKiB, h.params.Iterations, h.params.Parallelism,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

// Verify uses the parameters stored in the hash, not the current ones, so
// hashes made before a parameter change keep working.
func (h *Hasher) Verify(hash, password string) (bool, error) {
	params, salt, want, err := parse(hash)
	if err != nil {
		return false, err
	}
	got := h.derive(password, salt, params, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

func (h *Hasher) derive(password string, salt []byte, p Params, length uint32) []byte {
	h.slots <- struct{}{}
	defer func() { <-h.slots }()
	return argon2.IDKey([]byte(password), salt, p.Iterations, p.MemoryKiB, p.Parallelism, length)
}

func parse(hash string) (Params, []byte, []byte, error) {
	var p Params
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return p, nil, nil, errMalformedHash
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return p, nil, nil, errMalformedHash
	}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.MemoryKiB, &p.Iterations, &p.Parallelism); err != nil {
		return p, nil, nil, errMalformedHash
	}
	if p.MemoryKiB == 0 || p.MemoryKiB > maxMemoryKiB || p.Iterations == 0 || p.Iterations > maxIterations || p.Parallelism == 0 {
		return p, nil, nil, errMalformedHash
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) == 0 {
		return p, nil, nil, errMalformedHash
	}
	key, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(key) == 0 {
		return p, nil, nil, errMalformedHash
	}
	return p, salt, key, nil
}
