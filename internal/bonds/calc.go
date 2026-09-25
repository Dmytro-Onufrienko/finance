// Package bonds models government bonds (ОВДП): the NBU payment schedule,
// purchases (lots) and everything derived from them. Money is int64 kopecks,
// calendar dates are "YYYY-MM-DD" strings (they compare correctly as text).
package bonds

import (
	"slices"

	"finance/internal/modules/common/finmath"
)

const (
	TypeCoupon     = "coupon"
	TypeRedemption = "redemption"

	FundingSavings = "savings" // new money
	FundingPayouts = "payouts" // reinvested coupons/redemptions
)

type Status string

const (
	StatusActive Status = "active"
	StatusPaid   Status = "paid" // matured and redeemed
	StatusSold   Status = "sold"
)

// Payment is one scheduled payout for ONE bond (from NBU).
type Payment struct {
	Date   string
	Type   string
	Amount int64
}

type Bond struct {
	ID            int64
	ISIN          string
	Nominal       int64
	RateBP        int64 // NBU auction rate, display only — coupons come from Payments
	Kind          string
	IssueDate     string
	MaturityDate  string
	PayPeriodDays int
	Payments      []Payment // sorted by date
	NextCoupon    int64     // set by ListBonds only: next coupon per bond
}

// Lot is one purchase: Quantity bonds bought together.
type Lot struct {
	ID           int64
	OwnerID      int64
	OwnerName    string
	GroupID      int64 // 0 = personal
	Bank         string
	Quantity     int64
	Price        int64 // per bond, as paid
	Fee          int64
	PurchaseDate string
	Funding      string
	SoldAt       string // "" = not sold
	SaleAmount   int64  // whole lot
	Note         string
	Bond         Bond
}

// Cashflow is money the whole lot receives on a date.
type Cashflow struct {
	Date       string
	Coupon     int64
	Principal  int64 // redemption or sale proceeds
	IsSale     bool
	IsReceived bool
}

func (c Cashflow) Amount() int64 { return c.Coupon + c.Principal }

type Summary struct {
	Status        Status
	Invested      int64 // quantity*price + fee
	Coupons       int64 // all coupons this lot gets
	Principal     int64 // redemption (quantity*nominal) or sale amount
	Total         int64 // Coupons + Principal
	Received      int64 // already paid out (date <= today)
	Remaining     int64
	Profit        int64 // Total - Invested
	PaymentsTotal int   // payout dates
	PaymentsLeft  int
	Next          *Cashflow // nearest future payout
	Flows         []Cashflow
	Yield         float64 // annualised XIRR, e.g. 0.1621
	YieldOK       bool
}

// Summarize derives everything about a lot as of today ("YYYY-MM-DD").
// A lot gets the payments dated strictly after its purchase date; a sold lot
// stops at the sale date and gets the sale amount instead of redemption.
func Summarize(l Lot, today string) Summary {
	s := Summary{Status: status(l, today), Invested: l.Quantity*l.Price + l.Fee}

	byDate := map[string]*Cashflow{}
	var order []string
	add := func(date string) *Cashflow {
		if c, ok := byDate[date]; ok {
			return c
		}
		c := &Cashflow{Date: date}
		byDate[date] = c
		order = append(order, date)
		return c
	}
	for _, p := range l.Bond.Payments {
		if p.Date <= l.PurchaseDate || (l.SoldAt != "" && p.Date > l.SoldAt) {
			continue
		}
		if l.SoldAt != "" && p.Type == TypeRedemption {
			continue // sold before (or on) maturity: the buyer gets the nominal
		}
		c := add(p.Date)
		if p.Type == TypeCoupon {
			c.Coupon += p.Amount * l.Quantity
		} else {
			c.Principal += p.Amount * l.Quantity
		}
	}
	if l.SoldAt != "" {
		c := add(l.SoldAt)
		c.Principal += l.SaleAmount
		c.IsSale = true
	}

	slices.Sort(order)
	for _, d := range order {
		c := *byDate[d]
		c.IsReceived = c.Date <= today
		s.Flows = append(s.Flows, c)
		s.Coupons += c.Coupon
		s.Principal += c.Principal
		if c.IsReceived {
			s.Received += c.Amount()
		} else {
			s.Remaining += c.Amount()
			s.PaymentsLeft++
			if s.Next == nil {
				next := c
				s.Next = &next
			}
		}
	}
	s.PaymentsTotal = len(s.Flows)
	s.Total = s.Coupons + s.Principal
	s.Profit = s.Total - s.Invested
	s.Yield, s.YieldOK = finmath.XIRR(append([]finmath.Flow{{Date: l.PurchaseDate, Amount: -float64(s.Invested)}}, flowsOf(s.Flows)...))
	return s
}

func status(l Lot, today string) Status {
	switch {
	case l.SoldAt != "":
		return StatusSold
	case l.Bond.MaturityDate != "" && l.Bond.MaturityDate <= today:
		return StatusPaid
	default:
		return StatusActive
	}
}

// Portfolio aggregates lots of one view (personal or shared).
type Portfolio struct {
	Lots       int
	Invested   int64
	Total      int64
	Received   int64
	Remaining  int64
	Profit     int64
	Reinvested int64 // invested from payouts
	Free       int64 // received but not reinvested yet: Received - Reinvested
	Yield      float64
	YieldOK    bool
}

func Aggregate(lots []Lot, sums []Summary) Portfolio {
	var p Portfolio
	var flows []finmath.Flow
	for i, l := range lots {
		s := sums[i]
		p.Lots++
		p.Invested += s.Invested
		p.Total += s.Total
		p.Received += s.Received
		p.Remaining += s.Remaining
		p.Profit += s.Profit
		if l.Funding == FundingPayouts {
			p.Reinvested += s.Invested
		}
		flows = append(flows, finmath.Flow{Date: l.PurchaseDate, Amount: -float64(s.Invested)})
		flows = append(flows, flowsOf(s.Flows)...)
	}
	p.Free = p.Received - p.Reinvested
	p.Yield, p.YieldOK = finmath.XIRR(flows)
	return p
}

func flowsOf(cs []Cashflow) []finmath.Flow {
	out := make([]finmath.Flow, 0, len(cs))
	for _, c := range cs {
		out = append(out, finmath.Flow{Date: c.Date, Amount: float64(c.Amount())})
	}
	return out
}

// CouponRateBP is the annual coupon rate implied by the next coupon due after
// `today` (or the last one), in basis points: 83.75 × 2 / 1000 → 1675.
// Shown instead of the NBU auction rate, which often differs from the coupon.
func (b Bond) CouponRateBP(today string) int64 {
	var c *Payment
	for i := range b.Payments {
		if b.Payments[i].Type != TypeCoupon {
			continue
		}
		c = &b.Payments[i]
		if c.Date > today {
			break
		}
	}
	if c == nil {
		return 0
	}
	return b.rateOf(c.Amount)
}

// rateOf annualises one coupon: amount × payments-per-year / nominal, in bp.
func (b Bond) rateOf(coupon int64) int64 {
	if b.Nominal == 0 {
		return 0
	}
	perYear := int64(2)
	if b.PayPeriodDays > 0 {
		perYear = max(1, (365+int64(b.PayPeriodDays)/2)/int64(b.PayPeriodDays))
	}
	return (coupon*perYear*10000 + b.Nominal/2) / b.Nominal
}

// NextCouponRateBP is CouponRateBP for bonds loaded by ListBonds (no schedule).
func (b Bond) NextCouponRateBP() int64 { return b.rateOf(b.NextCoupon) }
