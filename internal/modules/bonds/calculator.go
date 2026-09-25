package bonds

import (
	"slices"

	"finance/internal/modules/common/finmath"
	"finance/internal/modules/common/money"
)

// Cashflow is money the whole purchase receives on one date.
type Cashflow struct {
	Date       string
	Coupon     money.Kopecks
	Principal  money.Kopecks // redemption, or sale proceeds
	IsSale     bool
	IsReceived bool // Date <= today
}

// Total is everything received on that date.
func (c Cashflow) Total() money.Kopecks { return c.Coupon + c.Principal }

// PurchaseCalculation is everything derived from a purchase as of a date.
type PurchaseCalculation struct {
	Status           PurchaseStatus
	Invested         money.Kopecks // quantity × price + fee
	CouponsTotal     money.Kopecks // all coupons this purchase gets
	PrincipalTotal   money.Kopecks // redemption (quantity × nominal) or sale amount
	TotalPayout      money.Kopecks // coupons + principal
	Received         money.Kopecks // already paid out
	Remaining        money.Kopecks // still to come
	Profit           money.Kopecks // total payout − invested
	PayoutCount      int           // payout dates (coupon + redemption on one day = one payout)
	PayoutsRemaining int
	NextPayout       *Cashflow
	Cashflows        []Cashflow
	Yield            float64 // effective annual yield (XIRR) on the price paid, e.g. 0.1621
	HasYield         bool
}

// CalculatePurchase derives everything about a purchase as of today.
//
// Rules: a purchase gets the payments dated strictly AFTER its purchase date
// (the coupon paid on the purchase day goes to the seller). A sold purchase
// stops at the sale date and gets the sale amount instead of the redemption.
func CalculatePurchase(purchase Purchase, today string) PurchaseCalculation {
	calculation := PurchaseCalculation{
		Status:   purchaseStatus(purchase, today),
		Invested: money.Kopecks(purchase.Quantity)*purchase.PricePerBond + purchase.Fee,
	}

	cashflowByDate := map[string]*Cashflow{}
	var payoutDates []string
	cashflowOn := func(date string) *Cashflow {
		if cashflow, ok := cashflowByDate[date]; ok {
			return cashflow
		}
		cashflow := &Cashflow{Date: date}
		cashflowByDate[date] = cashflow
		payoutDates = append(payoutDates, date)
		return cashflow
	}

	for _, payment := range purchase.Bond.Payments {
		afterPurchase := payment.Date > purchase.PurchaseDate
		beforeSale := !purchase.IsSold() || payment.Date <= purchase.SoldAt
		if !afterPurchase || !beforeSale {
			continue
		}
		amount := payment.AmountPerBond * money.Kopecks(purchase.Quantity)
		switch payment.Kind {
		case PaymentCoupon:
			cashflowOn(payment.Date).Coupon += amount
		case PaymentRedemption:
			if !purchase.IsSold() { // sold before maturity: the buyer gets the nominal
				cashflowOn(payment.Date).Principal += amount
			}
		}
	}
	if purchase.IsSold() {
		sale := cashflowOn(purchase.SoldAt)
		sale.Principal += purchase.SaleAmount
		sale.IsSale = true
	}

	slices.Sort(payoutDates)
	for _, date := range payoutDates {
		cashflow := *cashflowByDate[date]
		cashflow.IsReceived = cashflow.Date <= today
		calculation.Cashflows = append(calculation.Cashflows, cashflow)
		calculation.CouponsTotal += cashflow.Coupon
		calculation.PrincipalTotal += cashflow.Principal
		if cashflow.IsReceived {
			calculation.Received += cashflow.Total()
			continue
		}
		calculation.Remaining += cashflow.Total()
		calculation.PayoutsRemaining++
		if calculation.NextPayout == nil {
			next := cashflow
			calculation.NextPayout = &next
		}
	}
	calculation.PayoutCount = len(calculation.Cashflows)
	calculation.TotalPayout = calculation.CouponsTotal + calculation.PrincipalTotal
	calculation.Profit = calculation.TotalPayout - calculation.Invested
	calculation.Yield, calculation.HasYield = finmath.XIRR(purchaseFlows(purchase, calculation))
	return calculation
}

func purchaseStatus(purchase Purchase, today string) PurchaseStatus {
	switch {
	case purchase.IsSold():
		return StatusSold
	case purchase.Bond.MaturityDate != "" && purchase.Bond.MaturityDate <= today:
		return StatusRedeemed
	default:
		return StatusActive
	}
}

// purchaseFlows: the money paid (negative) and everything received, for XIRR.
func purchaseFlows(purchase Purchase, calculation PurchaseCalculation) []finmath.Flow {
	flows := []finmath.Flow{{Date: purchase.PurchaseDate, Amount: -calculation.Invested.Hryvnias()}}
	for _, cashflow := range calculation.Cashflows {
		flows = append(flows, finmath.Flow{Date: cashflow.Date, Amount: cashflow.Total().Hryvnias()})
	}
	return flows
}

// PortfolioTotals add up the purchases of one scope.
type PortfolioTotals struct {
	PurchaseCount int
	Invested      money.Kopecks
	TotalPayout   money.Kopecks
	Received      money.Kopecks
	Remaining     money.Kopecks
	Profit        money.Kopecks
	Reinvested    money.Kopecks // invested from payouts received earlier
	NotReinvested money.Kopecks // received but not put into new bonds yet
	Yield         float64
	HasYield      bool
}

// CalculatePortfolio totals purchases; calculations[i] belongs to purchases[i].
func CalculatePortfolio(purchases []Purchase, calculations []PurchaseCalculation) PortfolioTotals {
	var totals PortfolioTotals
	var flows []finmath.Flow
	for i, purchase := range purchases {
		calculation := calculations[i]
		totals.PurchaseCount++
		totals.Invested += calculation.Invested
		totals.TotalPayout += calculation.TotalPayout
		totals.Received += calculation.Received
		totals.Remaining += calculation.Remaining
		totals.Profit += calculation.Profit
		if purchase.Funding == FundingReinvestedPayouts {
			totals.Reinvested += calculation.Invested
		}
		flows = append(flows, purchaseFlows(purchase, calculation)...)
	}
	totals.NotReinvested = totals.Received - totals.Reinvested
	totals.Yield, totals.HasYield = finmath.XIRR(flows)
	return totals
}

// CouponRate is the annual coupon rate implied by the next coupon due after
// today (or the last one): 83.75 ₴ × 2 / 1000 ₴ → 16.75%. Shown instead of the
// NBU auction rate, which often differs from the actual coupon.
func (b Bond) CouponRate(today string) money.BasisPoints {
	var coupon *Payment
	for i := range b.Payments {
		if b.Payments[i].Kind != PaymentCoupon {
			continue
		}
		coupon = &b.Payments[i]
		if coupon.Date > today {
			break
		}
	}
	if coupon == nil {
		return 0
	}
	return b.annualRate(coupon.AmountPerBond)
}

// NextCouponRate is CouponRate for bonds from ListBondsOnSale (no schedule loaded).
func (b Bond) NextCouponRate() money.BasisPoints { return b.annualRate(b.NextCouponAmount) }

// annualRate: one coupon × coupons per year / nominal, rounded to a basis point.
func (b Bond) annualRate(coupon money.Kopecks) money.BasisPoints {
	if b.Nominal == 0 {
		return 0
	}
	couponsPerYear := int64(2)
	if b.CouponPeriodDays > 0 {
		couponsPerYear = max(1, (365+int64(b.CouponPeriodDays)/2)/int64(b.CouponPeriodDays))
	}
	return money.BasisPoints((int64(coupon)*couponsPerYear*10000 + int64(b.Nominal)/2) / int64(b.Nominal))
}
