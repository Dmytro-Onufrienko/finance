package bonds

import (
	"math"
	"testing"
)

// A 1000 UAH bond, 16.75%: coupon 83.75 every half-year, matures 2028-03-01.
func bond2028() Bond {
	return Bond{
		ISIN: "UA4000000001", Nominal: 100000, RateBP: 1675, MaturityDate: "2028-03-01",
		Payments: []Payment{
			{"2026-03-04", TypeCoupon, 8375},
			{"2026-09-02", TypeCoupon, 8375},
			{"2027-03-03", TypeCoupon, 8375},
			{"2027-09-01", TypeCoupon, 8375},
			{"2028-03-01", TypeCoupon, 8375},
			{"2028-03-01", TypeRedemption, 100000},
		},
	}
}

func lot9() Lot {
	return Lot{Quantity: 9, Price: 109000, PurchaseDate: "2026-03-10", Funding: FundingSavings, Bond: bond2028()}
}

func TestSummarizeActiveLot(t *testing.T) {
	s := Summarize(lot9(), "2026-09-23")

	// bought after the 2026-03-04 coupon → 4 coupons, redemption comes with the last one
	if s.Status != StatusActive {
		t.Fatalf("status %s", s.Status)
	}
	if s.Invested != 9*109000 {
		t.Errorf("invested %d", s.Invested)
	}
	if want := int64(4 * 8375 * 9); s.Coupons != want {
		t.Errorf("coupons %d, want %d", s.Coupons, want)
	}
	if s.Principal != 9*100000 {
		t.Errorf("principal %d", s.Principal)
	}
	if s.Total != s.Coupons+s.Principal || s.Profit != s.Total-s.Invested {
		t.Errorf("total/profit inconsistent: %+v", s)
	}
	// coupon + redemption on the same day count as one payout
	if s.PaymentsTotal != 4 {
		t.Errorf("payments total %d, want 4", s.PaymentsTotal)
	}
	// 2026-09-02 already paid
	if s.Received != 8375*9 || s.PaymentsLeft != 3 || s.Remaining != s.Total-s.Received {
		t.Errorf("received %d left %d remaining %d", s.Received, s.PaymentsLeft, s.Remaining)
	}
	if s.Next == nil || s.Next.Date != "2027-03-03" || s.Next.Amount() != 8375*9 {
		t.Errorf("next %+v", s.Next)
	}
	// premium price (1090 for 1000 nominal) → real yield below the 16.75% coupon
	if !s.YieldOK || s.Yield <= 0.05 || s.Yield >= 0.1675 {
		t.Errorf("yield %.4f ok=%v", s.Yield, s.YieldOK)
	}
}

func TestSummarizeCouponOnPurchaseDayIsNotOurs(t *testing.T) {
	l := lot9()
	l.PurchaseDate = "2026-09-02" // coupon paid that day goes to the seller
	if s := Summarize(l, "2026-09-23"); s.PaymentsTotal != 3 || s.Received != 0 {
		t.Fatalf("payments %d received %d", s.PaymentsTotal, s.Received)
	}
}

func TestSummarizePaidLot(t *testing.T) {
	s := Summarize(lot9(), "2028-03-01")
	if s.Status != StatusPaid || s.Remaining != 0 || s.Received != s.Total || s.Next != nil {
		t.Fatalf("%+v", s)
	}
}

func TestSummarizeSoldLot(t *testing.T) {
	l := lot9()
	l.SoldAt, l.SaleAmount = "2027-05-01", 9*101000
	s := Summarize(l, "2027-06-01")
	if s.Status != StatusSold {
		t.Fatalf("status %s", s.Status)
	}
	// coupons 2026-09-02 and 2027-03-03, then sale; nothing after
	if s.Coupons != 2*8375*9 || s.Principal != 9*101000 || s.PaymentsTotal != 3 || s.Remaining != 0 {
		t.Fatalf("%+v", s)
	}
	last := s.Flows[len(s.Flows)-1]
	if !last.IsSale || last.Date != "2027-05-01" {
		t.Fatalf("last flow %+v", last)
	}
}

func TestXIRR(t *testing.T) {
	r, ok := xirr([]flow{{"2025-01-01", -1000}, {"2026-01-01", 1100}})
	if !ok || math.Abs(r-0.10) > 1e-6 {
		t.Fatalf("got %.6f %v, want 0.10", r, ok)
	}
	if _, ok := xirr([]flow{{"2025-01-01", -1000}}); ok {
		t.Fatal("single flow must not solve")
	}
	if _, ok := xirr([]flow{{"2025-01-01", 1000}, {"2026-01-01", 1100}}); ok {
		t.Fatal("no negative flow must not solve")
	}
}

func TestAggregate(t *testing.T) {
	a := lot9()
	b := lot9()
	b.Quantity, b.Funding = 1, FundingPayouts
	lots := []Lot{a, b}
	sums := []Summary{Summarize(a, "2026-09-23"), Summarize(b, "2026-09-23")}
	p := Aggregate(lots, sums)
	if p.Lots != 2 || p.Invested != sums[0].Invested+sums[1].Invested {
		t.Fatalf("%+v", p)
	}
	if p.Reinvested != 109000 || p.Free != p.Received-p.Reinvested {
		t.Fatalf("reinvested %d free %d", p.Reinvested, p.Free)
	}
	if !p.YieldOK || math.Abs(p.Yield-sums[0].Yield) > 1e-6 { // same bond, same price → same yield
		t.Fatalf("portfolio yield %.5f vs lot %.5f", p.Yield, sums[0].Yield)
	}
}

func TestCouponRateBP(t *testing.T) {
	b := bond2028()
	b.PayPeriodDays = 182
	if got := b.CouponRateBP("2026-09-23"); got != 1675 {
		t.Fatalf("got %d, want 1675", got)
	}
	b.Payments[2].Amount = 9000 // next coupon changes → rate follows it
	if got := b.CouponRateBP("2026-09-23"); got != 1800 {
		t.Fatalf("got %d, want 1800", got)
	}
	b.PayPeriodDays = 364 // annual coupon
	if got := b.CouponRateBP("2026-09-23"); got != 900 {
		t.Fatalf("annual: got %d, want 900", got)
	}
	if got := b.CouponRateBP("2030-01-01"); got != 838 { // after last coupon → last one (8375 × 1)
		t.Fatalf("after maturity: got %d", got)
	}
}
