package deposits

import (
	"testing"

	"finance/internal/modules/common/money"
)

func deposit(mode InterestMode) Deposit {
	return Deposit{
		Rate: 1200, OpenDate: "2026-01-10", EndDate: "2027-01-10", InterestMode: mode, IncomeTaxRate: 1800, MilitaryLevyRate: 500,
		Operations: []Operation{{Date: "2026-01-10", Amount: 1_000_000}},
	} // 10 000 ₴
}

func count(s DepositCalculation, k EntryKind) (n int, sum money.Kopecks) {
	for _, e := range s.Statement {
		if e.Kind == k {
			n++
			sum += e.Amount
		}
	}
	return
}

func TestCapitalize(t *testing.T) {
	s := CalculateDeposit(deposit(InterestCapitalized), "2027-06-01")
	// only the final payout (last period's interest, together with the principal)
	for _, e := range s.Statement {
		if e.Kind == EntryPayout && e.Date != "2027-01-11" {
			t.Fatalf("capitalize must not pay out monthly: %+v", e)
		}
	}
	nc, capitalizedTotal := count(s, EntryCapitalization)
	if nc != 11 || capitalizedTotal <= 0 { // Feb 11 … Dec 11; January's interest comes with the return
		t.Fatalf("capitalizations %d sum %d", nc, capitalizedTotal)
	}
	// compound: more interest than simple payout mode
	p := CalculateDeposit(deposit(InterestPaidMonthly), "2027-06-01")
	if s.InterestFullTerm.Gross <= p.InterestFullTerm.Gross {
		t.Fatalf("capitalized interest %d must exceed simple %d", s.InterestFullTerm.Gross, p.InterestFullTerm.Gross)
	}
	_, ret := count(s, EntryReturn)
	if ret != 1_000_000+capitalizedTotal || s.Status != StatusMatured {
		t.Fatalf("return %d, want principal+capitalized %d; status %s", ret, 1_000_000+capitalizedTotal, s.Status)
	}
	// net = gross − 23% (per-posting rounding may shift a few kopecks)
	if d := s.InterestFullTerm.Net() - s.InterestFullTerm.Gross*77/100; d < -15 || d > 15 {
		t.Fatalf("net %d vs 77%% of %d", s.InterestFullTerm.Net(), s.InterestFullTerm.Gross)
	}
}

func TestPayAtEnd(t *testing.T) {
	s := CalculateDeposit(deposit(InterestAtEnd), "2026-06-01")
	n, paid := count(s, EntryPayout)
	if n != 1 || paid != s.InterestFullTerm.Net() {
		t.Fatalf("end mode: %d payouts of %d, want 1 of %d", n, paid, s.InterestFullTerm.Net())
	}
	if s.PaidToCard != 0 || s.NextPayout == nil || s.NextPayout.Date != "2027-01-11" {
		t.Fatalf("paid so far %d next %+v", s.PaidToCard, s.NextPayout)
	}
	// tax is still withheld monthly, so it is visible to date
	if s.InterestSoFar.IncomeTax == 0 || s.InterestSoFar.MilitaryLevy == 0 {
		t.Fatal("tax to date must accumulate")
	}
}

func TestAutoTopUpAndWithdrawal(t *testing.T) {
	d := deposit(InterestPaidMonthly)
	d.AutoTopUpAmount, d.AutoTopUpDay, d.AutoTopUpFrom = 100_000, 31, "2026-02-01" // 1000 ₴ on the 31st / last day
	d.Operations = append(d.Operations, Operation{Date: "2026-03-15", Amount: -200_000})
	s := CalculateDeposit(d, "2026-05-01")
	var dates []string
	for _, e := range s.Statement {
		if e.Kind == EntryTopUp && e.IsAutoTopUp && e.IsPast {
			dates = append(dates, e.Date)
		}
	}
	want := []string{"2026-02-28", "2026-03-31", "2026-04-30"}
	if len(dates) != 3 || dates[0] != want[0] || dates[1] != want[1] || dates[2] != want[2] {
		t.Fatalf("auto top-ups %v, want %v", dates, want)
	}
	if s.Contributed != 1_000_000+300_000-200_000 || s.Principal != s.Contributed {
		t.Fatalf("contributed %d principal %d", s.Contributed, s.Principal)
	}
	// future auto top-ups are part of the projection
	if s.InterestFullTerm.Gross <= s.InterestSoFar.Gross {
		t.Fatal("projection must go beyond today")
	}
}

func TestClosedEarly(t *testing.T) {
	d := deposit(InterestPaidMonthly)
	d.ClosedEarlyOn, d.ClosedAmount = "2026-04-20", 1_000_500
	s := CalculateDeposit(d, "2026-06-01")
	last := s.Statement[len(s.Statement)-1]
	if s.Status != StatusClosedEarly || last.Kind != EntryEarlyClosing || last.Amount != 1_000_500 || last.BalanceAfter != 0 {
		t.Fatalf("status %s last %+v", s.Status, last)
	}
	for _, e := range s.Statement {
		if e.Date > "2026-04-20" {
			t.Fatalf("event after closing: %+v", e)
		}
	}
	if s.Principal != 0 || s.NextPayout != nil {
		t.Fatalf("closed deposit: principal %d next %+v", s.Principal, s.NextPayout)
	}
	if n, _ := count(s, EntryReturn); n != 0 {
		t.Fatal("no regular principal return after early closing")
	}
}

func TestPayoutDayClamp(t *testing.T) {
	// opened on the 30th → payouts on the 31st, or the last day of shorter
	// months; the first one a month after opening (nothing accrued before)
	d := Deposit{
		Rate: 1000, OpenDate: "2026-01-30", EndDate: "2026-06-30", InterestMode: InterestPaidMonthly, IncomeTaxRate: 1800, MilitaryLevyRate: 500,
		Operations: []Operation{{Date: "2026-01-30", Amount: 1_000_000}},
	}
	var days []string
	for _, e := range CalculateDeposit(d, "2026-01-30").Statement {
		if e.Kind == EntryPayout {
			days = append(days, e.Date)
		}
	}
	want := []string{"2026-02-28", "2026-03-31", "2026-04-30", "2026-05-31", "2026-06-30", "2026-07-01"}
	if len(days) != len(want) {
		t.Fatalf("payout days %v, want %v", days, want)
	}
	for i := range want {
		if days[i] != want[i] {
			t.Fatalf("payout days %v, want %v", days, want)
		}
	}
}
