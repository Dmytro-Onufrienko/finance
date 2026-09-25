package bonds

import (
	"math"
	"testing"
)

// A 1000 ₴ bond with a 16.75% coupon: 83.75 ₴ every half-year, matures 2028-03-01.
func bondMaturing2028() Bond {
	return Bond{
		ISIN: "UA4000000001", Nominal: 100000, AuctionRate: 1675, MaturityDate: "2028-03-01", CouponPeriodDays: 182,
		Payments: []Payment{
			{Date: "2026-03-04", Kind: PaymentCoupon, AmountPerBond: 8375},
			{Date: "2026-09-02", Kind: PaymentCoupon, AmountPerBond: 8375},
			{Date: "2027-03-03", Kind: PaymentCoupon, AmountPerBond: 8375},
			{Date: "2027-09-01", Kind: PaymentCoupon, AmountPerBond: 8375},
			{Date: "2028-03-01", Kind: PaymentCoupon, AmountPerBond: 8375},
			{Date: "2028-03-01", Kind: PaymentRedemption, AmountPerBond: 100000},
		},
	}
}

// Nine bonds at 1090 ₴, bought after the first coupon.
func purchaseOfNine() Purchase {
	return Purchase{Quantity: 9, PricePerBond: 109000, PurchaseDate: "2026-03-10", Funding: FundingNewSavings, Bond: bondMaturing2028()}
}

func TestActivePurchase(t *testing.T) {
	calculation := CalculatePurchase(purchaseOfNine(), "2026-09-23")

	if calculation.Status != StatusActive {
		t.Fatalf("status %s", calculation.Status)
	}
	if calculation.Invested != 9*109000 {
		t.Errorf("invested %d", calculation.Invested)
	}
	// bought after the 2026-03-04 coupon → 4 coupons, the redemption comes with the last one
	if calculation.CouponsTotal != 4*8375*9 || calculation.PrincipalTotal != 9*100000 {
		t.Errorf("coupons %d principal %d", calculation.CouponsTotal, calculation.PrincipalTotal)
	}
	if calculation.TotalPayout != calculation.CouponsTotal+calculation.PrincipalTotal || calculation.Profit != calculation.TotalPayout-calculation.Invested {
		t.Errorf("totals inconsistent: %+v", calculation)
	}
	// coupon + redemption on the same day count as one payout
	if calculation.PayoutCount != 4 {
		t.Errorf("payout count %d, want 4", calculation.PayoutCount)
	}
	// 2026-09-02 already paid
	if calculation.Received != 8375*9 || calculation.PayoutsRemaining != 3 || calculation.Remaining != calculation.TotalPayout-calculation.Received {
		t.Errorf("received %d remaining payouts %d remaining %d", calculation.Received, calculation.PayoutsRemaining, calculation.Remaining)
	}
	if next := calculation.NextPayout; next == nil || next.Date != "2027-03-03" || next.Total() != 8375*9 {
		t.Errorf("next payout %+v", next)
	}
	// paid 1090 for a 1000 nominal → the real yield is below the 16.75% coupon
	if !calculation.HasYield || calculation.Yield <= 0.05 || calculation.Yield >= 0.1675 {
		t.Errorf("yield %.4f", calculation.Yield)
	}
}

func TestCouponOnPurchaseDayGoesToSeller(t *testing.T) {
	purchase := purchaseOfNine()
	purchase.PurchaseDate = "2026-09-02"
	if calculation := CalculatePurchase(purchase, "2026-09-23"); calculation.PayoutCount != 3 || calculation.Received != 0 {
		t.Fatalf("payouts %d received %d", calculation.PayoutCount, calculation.Received)
	}
}

func TestRedeemedPurchase(t *testing.T) {
	calculation := CalculatePurchase(purchaseOfNine(), "2028-03-01")
	if calculation.Status != StatusRedeemed || calculation.Remaining != 0 || calculation.Received != calculation.TotalPayout || calculation.NextPayout != nil {
		t.Fatalf("%+v", calculation)
	}
}

func TestSoldPurchase(t *testing.T) {
	purchase := purchaseOfNine()
	purchase.SoldAt, purchase.SaleAmount = "2027-05-01", 9*101000
	calculation := CalculatePurchase(purchase, "2027-06-01")
	if calculation.Status != StatusSold {
		t.Fatalf("status %s", calculation.Status)
	}
	// coupons 2026-09-02 and 2027-03-03, then the sale; nothing after
	if calculation.CouponsTotal != 2*8375*9 || calculation.PrincipalTotal != 9*101000 || calculation.PayoutCount != 3 || calculation.Remaining != 0 {
		t.Fatalf("%+v", calculation)
	}
	if last := calculation.Cashflows[len(calculation.Cashflows)-1]; !last.IsSale || last.Date != "2027-05-01" {
		t.Fatalf("last cashflow %+v", last)
	}
}

func TestPortfolioTotals(t *testing.T) {
	savings := purchaseOfNine()
	reinvested := purchaseOfNine()
	reinvested.Quantity, reinvested.Funding = 1, FundingReinvestedPayouts
	purchases := []Purchase{savings, reinvested}
	calculations := []PurchaseCalculation{CalculatePurchase(savings, "2026-09-23"), CalculatePurchase(reinvested, "2026-09-23")}

	totals := CalculatePortfolio(purchases, calculations)
	if totals.PurchaseCount != 2 || totals.Invested != calculations[0].Invested+calculations[1].Invested {
		t.Fatalf("%+v", totals)
	}
	if totals.Reinvested != 109000 || totals.NotReinvested != totals.Received-totals.Reinvested {
		t.Fatalf("reinvested %d not reinvested %d", totals.Reinvested, totals.NotReinvested)
	}
	// same bond, same price → the portfolio yield equals the purchase yield
	if !totals.HasYield || math.Abs(totals.Yield-calculations[0].Yield) > 1e-6 {
		t.Fatalf("portfolio yield %.5f vs purchase %.5f", totals.Yield, calculations[0].Yield)
	}
}

func TestCouponRate(t *testing.T) {
	bond := bondMaturing2028()
	if rate := bond.CouponRate("2026-09-23"); rate != 1675 {
		t.Fatalf("got %d, want 1675", rate)
	}
	bond.Payments[2].AmountPerBond = 9000 // the next coupon changes → the rate follows it
	if rate := bond.CouponRate("2026-09-23"); rate != 1800 {
		t.Fatalf("got %d, want 1800", rate)
	}
	bond.CouponPeriodDays = 364 // yearly coupon
	if rate := bond.CouponRate("2026-09-23"); rate != 900 {
		t.Fatalf("yearly: got %d, want 900", rate)
	}
	if rate := bond.CouponRate("2030-01-01"); rate != 838 { // after the last coupon → the last one (8375 × 1)
		t.Fatalf("after maturity: got %d", rate)
	}
}
