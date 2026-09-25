package security

import (
	"strings"
	"testing"
	"time"
)

var fast = Params{Memory: 1024, Time: 1, Threads: 1}

func TestPasswordHashVerify(t *testing.T) {
	h, err := HashPassword("correct horse battery", fast)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=1024,t=1,p=1$") {
		t.Fatalf("unexpected PHC: %s", h)
	}
	h2, _ := HashPassword("correct horse battery", fast)
	if h == h2 {
		t.Fatal("salt must differ between hashes")
	}
	if ok, rehash, err := VerifyPassword("correct horse battery", h, fast); !ok || rehash || err != nil {
		t.Fatalf("verify: %v %v %v", ok, rehash, err)
	}
	if ok, _, _ := VerifyPassword("wrong password!!", h, fast); ok {
		t.Fatal("wrong password accepted")
	}
	if ok, rehash, _ := VerifyPassword("correct horse battery", h, Params{Memory: 2048, Time: 1, Threads: 1}); !ok || !rehash {
		t.Fatal("expected needsRehash with changed params")
	}
	for _, bad := range []string{"", "$argon2i$v=19$m=1,t=1,p=1$a$b", "$argon2id$v=19$m=x$a$b", "plain"} {
		if _, _, err := VerifyPassword("x", bad, fast); err == nil {
			t.Errorf("expected error for %q", bad)
		}
	}
}

func TestValidatePassword(t *testing.T) {
	if ValidatePassword("") == nil {
		t.Error("empty password accepted")
	}
	for _, ok := range []string{"1", "a b", "ї!@#$%^&*()"} {
		if ValidatePassword(ok) != nil {
			t.Errorf("%q rejected — any non-empty password is allowed", ok)
		}
	}
	if ValidatePassword(strings.Repeat("a", MaxInputLen+1)) == nil {
		t.Error("oversized password accepted")
	}
}

// TestDefaultParamsTiming logs hashing time for DefaultParams (tune for ~200–400 ms on the server).
func TestDefaultParamsTiming(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	start := time.Now()
	if _, err := HashPassword("measure-me-please", DefaultParams); err != nil {
		t.Fatal(err)
	}
	t.Logf("argon2id %+v: %v", DefaultParams, time.Since(start))
}
