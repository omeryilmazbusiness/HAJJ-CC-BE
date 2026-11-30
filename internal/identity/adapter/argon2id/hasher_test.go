package argon2id_test

import (
	"strings"
	"sync"
	"testing"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/adapter/argon2id"
)

// cheap keeps the tests fast; the algorithm is the same at any cost.
var cheap = argon2id.Params{MemoryKiB: 64, Iterations: 1, Parallelism: 1}

func TestHashAndVerify(t *testing.T) {
	h := argon2id.New(cheap)
	hash, err := h.Hash("correct horse battery")
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$m=64,t=1,p=1$") {
		t.Errorf("hash %q is not a PHC string describing its own parameters", hash)
	}
	if strings.Contains(hash, "correct horse") {
		t.Error("the hash contains the password")
	}

	if ok, err := h.Verify(hash, "correct horse battery"); err != nil || !ok {
		t.Errorf("Verify with the right password = %t, %v", ok, err)
	}
	for _, wrong := range []string{"", "correct horse batter", "correct horse battery ", "Correct horse battery"} {
		if ok, err := h.Verify(hash, wrong); err != nil || ok {
			t.Errorf("Verify(%q) = %t, %v; want false", wrong, ok, err)
		}
	}
}

// The same password must never produce the same hash, or equal passwords
// would be visible in the database.
func TestHashIsSalted(t *testing.T) {
	h := argon2id.New(cheap)
	first, _ := h.Hash("same password")
	second, _ := h.Hash("same password")
	if first == second {
		t.Error("two hashes of one password are identical")
	}
}

// Raising the cost must not lock out everyone whose hash predates it.
func TestVerifyUsesTheParametersOfTheHash(t *testing.T) {
	old, err := argon2id.New(cheap).Hash("long-lived password")
	if err != nil {
		t.Fatal(err)
	}
	stronger := argon2id.New(argon2id.Params{MemoryKiB: 128, Iterations: 2, Parallelism: 2})
	if ok, err := stronger.Verify(old, "long-lived password"); err != nil || !ok {
		t.Errorf("Verify of an older hash = %t, %v", ok, err)
	}
}

func TestDefaultParamsFollowOWASP(t *testing.T) {
	if p := argon2id.DefaultParams; p.MemoryKiB < 19*1024 || p.Iterations < 2 || p.Parallelism < 1 {
		t.Errorf("default parameters %+v are below OWASP's minimum (m=19MiB, t=2, p=1)", p)
	}
	h := argon2id.New(argon2id.DefaultParams)
	hash, err := h.Hash("production strength")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := h.Verify(hash, "production strength"); err != nil || !ok {
		t.Errorf("Verify = %t, %v", ok, err)
	}
}

func TestVerifyRejectsMalformedHashes(t *testing.T) {
	h := argon2id.New(cheap)
	valid, _ := h.Hash("password")
	parts := strings.Split(valid, "$")

	malformed := map[string]string{
		"empty":              "",
		"plain text":         "password",
		"another algorithm":  strings.Replace(valid, "argon2id", "argon2i", 1),
		"bcrypt":             "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy",
		"another version":    strings.Replace(valid, "v=19", "v=16", 1),
		"missing key":        strings.Join(parts[:5], "$"),
		"empty key":          strings.Join(parts[:5], "$") + "$",
		"salt not base64":    strings.Join([]string{"", parts[1], parts[2], parts[3], "***", parts[5]}, "$"),
		"zero memory":        strings.Replace(valid, "m=64", "m=0", 1),
		"zero iterations":    strings.Replace(valid, "t=1", "t=0", 1),
		"zero parallelism":   strings.Replace(valid, "p=1", "p=0", 1),
		"absurd memory":      strings.Replace(valid, "m=64", "m=4294967295", 1),
		"absurd iterations":  strings.Replace(valid, "t=1", "t=1000000", 1),
		"parameters garbled": strings.Replace(valid, "m=64,t=1,p=1", "m=64;t=1;p=1", 1),
	}
	for name, hash := range malformed {
		// An error, not "false": a broken stored hash is a fault to notice,
		// not a wrong password.
		if ok, err := h.Verify(hash, "password"); err == nil || ok {
			t.Errorf("%s: Verify = %t, %v; want an error", name, ok, err)
		}
	}
}

func TestConcurrentUse(t *testing.T) {
	h := argon2id.New(cheap)
	hash, _ := h.Hash("shared")

	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			if ok, err := h.Verify(hash, "shared"); err != nil || !ok {
				t.Errorf("Verify = %t, %v", ok, err)
			}
		})
	}
	wg.Wait()
}
