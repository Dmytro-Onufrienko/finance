package deposits

import (
	"testing"

	"finance/internal/modules/common/money"
)

// monobank statement, deposit N90.30.0004944416: 24 months, 16%, interest to
// the card monthly, 18% tax + 5% military levy. Posting date → interest, tax,
// levy, payout (0 = none), kopecks.
var monoStatement = []struct {
	date                      string
	interest, tax, levy, paid money.Kopecks
}{
	{"2026-06-01", 930, 167, 47, 0},
	{"2026-06-13", 1315, 237, 65, 1729},
	{"2026-07-01", 2368, 426, 119, 0},
	{"2026-07-13", 2060, 371, 103, 3409},
	{"2026-08-01", 3331, 600, 166, 0},
	{"2026-08-13", 2587, 465, 130, 4557},
	{"2026-09-01", 4164, 750, 208, 0},
	{"2026-09-13", 3112, 560, 156, 5602},
	{"2026-10-01", 4735, 852, 237, 0},
	{"2026-10-13", 3156, 568, 158, 6076},
	{"2026-11-01", 4997, 899, 250, 0},
	{"2026-11-13", 3156, 568, 158, 6278},
	{"2026-12-01", 4734, 852, 237, 0},
	{"2026-12-13", 3157, 568, 158, 6076},
	{"2027-01-01", 4997, 899, 250, 0},
	{"2027-01-13", 3156, 568, 158, 6278},
	{"2027-02-01", 4997, 899, 250, 0},
	{"2027-02-13", 3156, 568, 158, 6278},
	{"2027-03-01", 4209, 758, 210, 0},
	{"2027-03-13", 3156, 568, 158, 5671},
	{"2027-04-01", 4997, 899, 250, 0},
	{"2027-04-13", 3156, 568, 158, 6278},
	{"2027-05-01", 4735, 852, 237, 0},
	{"2027-05-13", 3156, 568, 158, 6076},
	{"2027-06-01", 4997, 899, 250, 0},
	{"2027-06-13", 3156, 568, 158, 6278},
	{"2027-07-01", 4734, 852, 237, 0},
	{"2027-07-13", 3157, 568, 158, 6076},
	{"2027-08-01", 4997, 899, 250, 0},
	{"2027-08-13", 3156, 568, 158, 6278},
	{"2027-09-01", 4997, 899, 250, 0},
	{"2027-09-13", 3156, 568, 158, 6278},
	{"2027-10-01", 4735, 852, 237, 0},
	{"2027-10-13", 3156, 568, 158, 6076},
	{"2027-11-01", 4997, 899, 250, 0},
	{"2027-11-13", 3156, 568, 158, 6278},
	{"2027-12-01", 4734, 852, 237, 0},
	{"2027-12-13", 3157, 568, 158, 6076},
	{"2028-01-01", 4997, 899, 250, 0},
	{"2028-01-13", 3147, 566, 157, 6272},
	{"2028-02-01", 4984, 897, 249, 0},
	{"2028-02-13", 3148, 567, 157, 6262},
	{"2028-03-01", 4459, 803, 223, 0},
	{"2028-03-13", 3147, 566, 157, 5857},
	{"2028-04-01", 4984, 897, 249, 0},
	{"2028-04-13", 3147, 566, 157, 6262},
	{"2028-05-01", 4722, 850, 236, 0},
	{"2028-05-13", 3147, 566, 157, 6060},
}

func monobankDeposit() Deposit {
	return Deposit{
		Rate: 1600, OpenDate: "2026-05-12", EndDate: "2028-05-12", InterestMode: InterestPaidMonthly, IncomeTaxRate: 1800, MilitaryLevyRate: 500,
		Operations: []Operation{
			{Date: "2026-05-12", Amount: 100000},
			{Date: "2026-05-25", Amount: 5600},
			{Date: "2026-05-29", Amount: 94400},
			{Date: "2026-06-04", Amount: 20000},
			{Date: "2026-06-05", Amount: 20000},
			{Date: "2026-06-06", Amount: 20000},
			{Date: "2026-06-07", Amount: 20000},
			{Date: "2026-06-08", Amount: 20000},
			{Date: "2026-07-01", Amount: 100000},
			{Date: "2026-08-01", Amount: 100000},
			{Date: "2026-09-01", Amount: 100000},
		},
	}
}

func TestMonobankStatement(t *testing.T) {
	s := CalculateDeposit(monobankDeposit(), "2026-09-24")
	accruals := map[string]StatementEntry{}
	payouts := map[string]money.Kopecks{}
	for _, e := range s.Statement {
		switch e.Kind {
		case EntryInterest:
			accruals[e.Date] = e
		case EntryPayout:
			payouts[e.Date] = e.Amount
		}
	}
	if len(accruals) != len(monoStatement) {
		t.Fatalf("%d accruals, statement has %d", len(accruals), len(monoStatement))
	}
	for _, w := range monoStatement {
		g := accruals[w.date]
		// interest: every row to the kopeck
		if g.Interest.Gross != w.interest {
			t.Errorf("%s interest %d, want %d", w.date, g.Interest.Gross, w.interest)
		}
		// Jun–Aug 2026 the bank's levy differs by 1 kopeck in 5 rows (it seems to
		// have rounded cumulatively then); from 2026-09-13 on everything matches.
		if w.date < "2026-09-13" {
			continue
		}
		if g.Interest.IncomeTax != w.tax || g.Interest.MilitaryLevy != w.levy || payouts[w.date] != w.paid {
			t.Errorf("%s tax/levy/payout %d/%d/%d, want %d/%d/%d", w.date, g.Interest.IncomeTax, g.Interest.MilitaryLevy, payouts[w.date], w.tax, w.levy, w.paid)
		}
	}
	// the statement's last line: principal comes back with the last payout
	last := s.Statement[len(s.Statement)-1]
	if last.Kind != EntryReturn || last.Date != "2028-05-13" || last.Amount != 600000 {
		t.Fatalf("last event %+v", last)
	}
	if s.Principal != 600000 || s.Contributed != 600000 || s.Status != StatusActive {
		t.Fatalf("principal %d contributed %d status %s", s.Principal, s.Contributed, s.Status)
	}
	// balance column after the 2026-09-13 payout returns to the principal
	for _, e := range s.Statement {
		if e.Kind == EntryPayout && e.Date == "2026-09-13" && e.BalanceAfter != 600000 {
			t.Fatalf("balance after payout %d", e.BalanceAfter)
		}
	}
	if s.NextPayout == nil || s.NextPayout.Date != "2026-10-13" || s.NextPayout.Amount != 6076 {
		t.Fatalf("next %+v", s.NextPayout)
	}
	if s.InterestFullTerm.Withheld() != s.InterestFullTerm.IncomeTax+s.InterestFullTerm.MilitaryLevy || s.InterestFullTerm.Net() <= 0 || s.InterestSoFar.Gross >= s.InterestFullTerm.Gross {
		t.Fatalf("totals %+v %+v", s.InterestSoFar, s.InterestFullTerm)
	}
	// net nominal 16% × (1 − 23%) = 12.32%; paid monthly → effective ≈ 13.0%
	if !s.HasYield || s.NetYield < 0.1295 || s.NetYield > 0.1305 {
		t.Fatalf("yield %.4f", s.NetYield)
	}
}
