package security

import (
	"testing"
	"time"
)

func TestLimiter(t *testing.T) {
	now := time.Unix(0, 0)
	l := NewLimiter(5, 15*time.Minute, 15*time.Minute)
	l.Now = func() time.Time { return now }

	for i := range 4 {
		l.Fail("ip:1", "user:a")
		if !l.Allowed("ip:1") {
			t.Fatalf("blocked after %d failures", i+1)
		}
	}
	l.Fail("ip:1", "user:a")
	if l.Allowed("ip:1") || l.Allowed("user:a") || l.Allowed("ip:2", "user:a") {
		t.Fatal("expected block after 5 failures (by IP and by username)")
	}
	if !l.Allowed("ip:2", "user:b") {
		t.Fatal("unrelated keys must not be blocked")
	}
	now = now.Add(15*time.Minute + time.Second)
	if !l.Allowed("ip:1", "user:a") {
		t.Fatal("block should expire")
	}

	// failures outside the window don't accumulate
	for range 4 {
		l.Fail("ip:3")
		now = now.Add(5 * time.Minute)
	}
	if !l.Allowed("ip:3") {
		t.Fatal("old failures should slide out of the window")
	}

	l.Fail("user:c")
	l.Reset("user:c")
	if len(l.m) > 3 {
		t.Fatalf("map not garbage-collected: %d entries", len(l.m))
	}
}
