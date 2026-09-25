// Package bonds is the ОВДП module: bonds and their payment schedules synced
// from the NBU, the user's purchases, and everything calculated from them.
//
// Files:
//
//	models.go          domain types
//	calculator.go      what a purchase / portfolio earns (pure functions)
//	nbu_client.go      downloading bonds from the NBU open data
//	repository.go      SQL
//	schemas.go         the purchase form and its validation
//	service.go         page data and the daily NBU sync
//	router.go          routes and HTTP handlers
//	*_page.templ       pages; other .templ files are their components
package bonds

import (
	"finance/internal/modules/common/money"
)

// PaymentKind tells a coupon from the return of the nominal at maturity.
type PaymentKind string

const (
	PaymentCoupon     PaymentKind = "coupon"
	PaymentRedemption PaymentKind = "redemption"
)

// Payment is one scheduled payout for ONE bond, as published by the NBU.
type Payment struct {
	Date          string // "YYYY-MM-DD"
	Kind          PaymentKind
	AmountPerBond money.Kopecks
}

// Bond is a government bond (ОВДП) from the NBU list.
type Bond struct {
	ID          int64
	ISIN        string
	Nominal     money.Kopecks // paid back per bond at maturity
	AuctionRate money.BasisPoints
	// Kind is the NBU category: "Середньострокові", "Довгострокові інфляційні", …
	Kind             string
	IssueDate        string
	MaturityDate     string
	CouponPeriodDays int       // 182 for half-yearly coupons
	Payments         []Payment // sorted by date; the source of truth for all calculations
	// NextCouponAmount is filled only by Repository.ListBondsOnSale, which
	// loads no schedule: enough to show the coupon rate in the purchase form.
	NextCouponAmount money.Kopecks
}

// FundingSource is where the money for a purchase came from.
type FundingSource string

const (
	FundingNewSavings        FundingSource = "savings"
	FundingReinvestedPayouts FundingSource = "payouts" // coupons or redemptions received earlier
)

// Purchase is one asset: several bonds of one ISIN bought together.
type Purchase struct {
	ID           int64
	OwnerID      int64
	OwnerName    string
	GroupID      int64 // 0 = personal
	Bank         string
	Quantity     int64
	PricePerBond money.Kopecks // as actually paid, incl. accrued coupon
	Fee          money.Kopecks
	PurchaseDate string
	Funding      FundingSource
	SoldAt       string        // "" = not sold
	SaleAmount   money.Kopecks // for the whole purchase
	Note         string
	Bond         Bond
}

// IsSold reports whether the purchase was sold before maturity.
func (p Purchase) IsSold() bool { return p.SoldAt != "" }

// PurchaseStatus is derived from dates, never stored.
type PurchaseStatus string

const (
	StatusActive   PurchaseStatus = "active"
	StatusRedeemed PurchaseStatus = "redeemed" // matured and paid back
	StatusSold     PurchaseStatus = "sold"
)

// PurchaseInput is a validated purchase form, ready to be stored.
type PurchaseInput struct {
	ISIN         string
	Bank         string
	Quantity     int64
	PricePerBond money.Kopecks
	Fee          money.Kopecks
	PurchaseDate string
	Funding      FundingSource
	Shared       bool
	SoldAt       string
	SaleAmount   money.Kopecks
	Note         string
}
