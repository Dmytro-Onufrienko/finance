package finmath

import (
	"math"
	"testing"
)

func TestXIRR(t *testing.T) {
	r, ok := XIRR([]Flow{{"2025-01-01", -1000}, {"2026-01-01", 1100}})
	if !ok || math.Abs(r-0.10) > 1e-6 {
		t.Fatalf("got %.6f %v, want 0.10", r, ok)
	}
	if _, ok := XIRR([]Flow{{"2025-01-01", -1000}}); ok {
		t.Fatal("single flow must not solve")
	}
	if _, ok := XIRR([]Flow{{"2025-01-01", 1000}, {"2026-01-01", 1100}}); ok {
		t.Fatal("no negative flow must not solve")
	}
}
