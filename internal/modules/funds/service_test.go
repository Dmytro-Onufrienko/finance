package funds

import (
	"slices"
	"testing"
)

// The group view adds the holdings up; a holding counts on every date with
// its latest point.
func TestSummarizeGroup(t *testing.T) {
	alice := Calculate(Holding{Fund: reit, Deposits: []Deposit{firstDeposit()}, Prices: reitPrices(), Dividends: reitDividends()}, today)
	bob := Calculate(Holding{
		Fund: reit, Settings: Settings{AutoReinvest: true}, Prices: reitPrices(), Dividends: reitDividends(),
		Deposits: []Deposit{{ID: 2, Date: "2026-08-20", Amount: 100000, Price: 116000}}, // 86 at 11,60
	}, today)
	summary := Summarize([]Calculation{alice, bob}, reitDividends())

	if summary.Invested != 253000 || summary.Certificates != 131+86 || summary.Value != alice.Value+bob.Value {
		t.Fatalf("invested %d, certificates %d, value %d", summary.Invested, summary.Certificates, summary.Value)
	}
	// August: alice's 131 to the card, bob's 86 reinvested.
	august := summary.Dividends[0]
	if august.Dividend.Period != "2026-08" || august.Certificates != 217 || august.PaidToCard != alice.Dividends[1].Net || august.Reinvested != bob.Dividends[0].Net {
		t.Fatalf("august %+v", august)
	}
	if len(summary.Dividends) != 2 || !summary.HasYield {
		t.Fatalf("%d months, yield %v", len(summary.Dividends), summary.HasYield)
	}
	dates := []string{}
	for _, point := range summary.History {
		dates = append(dates, point.Date)
	}
	if !slices.Equal(dates, []string{"2026-07-01", "2026-08-10", "2026-08-20", "2026-09-10", "2026-09-25"}) {
		t.Fatalf("dates %v", dates)
	}
	// On 10.08 only alice holds anything.
	if summary.History[1].Invested != 153000 || summary.History[2].Invested != 253000 {
		t.Fatalf("history %+v", summary.History)
	}
}
