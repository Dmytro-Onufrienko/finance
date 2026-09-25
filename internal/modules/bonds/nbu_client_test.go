package bonds

import (
	"encoding/json"
	"os"
	"testing"
)

func TestParseNBUNumber(t *testing.T) {
	for input, want := range map[string]int64{"1000": 100000, "62.5": 6250, "81.75": 8175, "16.35": 1635, "0": 0, "4.170": 417} {
		if got, err := parseNBUNumber(json.Number(input)); err != nil || got != want {
			t.Errorf("%s → %d, %v; want %d", input, got, err, want)
		}
	}
	for _, bad := range []string{"1.234", "abc", "1e3"} {
		if _, err := parseNBUNumber(json.Number(bad)); err == nil {
			t.Errorf("%s: expected an error", bad)
		}
	}
}

// testdata/nbu.json holds real NBU entries: two hryvnia bonds and one in USD.
func readTestBonds(t *testing.T) []Bond {
	t.Helper()
	file, err := os.Open("testdata/nbu.json")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	bonds, err := ParseNBUResponse(file)
	if err != nil {
		t.Fatal(err)
	}
	return bonds
}

func TestParseNBUResponse(t *testing.T) {
	bonds := readTestBonds(t)
	if len(bonds) != 2 {
		t.Fatalf("want 2 hryvnia bonds (USD skipped), got %d", len(bonds))
	}
	bond := bonds[0]
	if bond.ISIN != "UA4000236624" || bond.Nominal != 100000 || bond.AuctionRate != 1635 || bond.MaturityDate != "2026-10-14" {
		t.Fatalf("%+v", bond)
	}
	last := bond.Payments[len(bond.Payments)-1]
	if last.Kind != PaymentRedemption || last.AmountPerBond != 100000 || bond.Payments[0].AmountPerBond != 8175 {
		t.Fatalf("payments %+v", bond.Payments)
	}
}
