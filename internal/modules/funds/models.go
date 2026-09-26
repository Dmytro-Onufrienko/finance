// Package funds is the investment-fund module (Inzhur REIT for now). A user
// enters only deposits — money spent on certificates; prices and dividends
// are collected from public sources, and everything else is calculated.
//
// Files:
//
//	models.go             domain types
//	calculator.go         the engine: replays deposits, dividends and reinvestment day by day
//	repository.go         SQL
//	schemas.go            forms and their validation
//	service.go            page data
//	router.go             routes and HTTP handlers
//	*_page.templ          pages; other .templ files are their components
package funds

import "finance/internal/modules/common/money"

// Source says where a price or dividend came from. Manual values win: the
// collector never overwrites them.
type Source string

const (
	SourceAuto   Source = "auto"
	SourceManual Source = "manual"
)

// Fund is one fund with its rules (a row in funds, not code).
type Fund struct {
	ID                int64
	Code              string // "inzhur_reit"
	Name              string
	Provider          string
	HasDividends      bool
	DividendDay       int               // paid on this day of the next month (or the next weekday)
	DividendTaxRate   money.BasisPoints // 14%: 9% ПДФО + 5% військовий збір
	PriceSourceURL    string
	DividendSourceURL string
}

// Price of one certificate on a day.
type Price struct {
	Date      string
	BuyPrice  money.PriceE4 // what a purchase costs
	NAV       money.PriceE4 // ВЧА: valuation and reinvestment price
	Source    Source
	UpdatedBy string // who entered or confirmed a manual price
}

// Dividend per certificate for a month.
type Dividend struct {
	Period              string // "2026-08"
	PayoutDate          string
	GrossPerCertificate money.PriceE4
	NetPerCertificate   money.PriceE4 // 0 = not published
	Source              Source
	SourceURL           string
	UpdatedBy           string // who entered a manual value
}

// Deposit is money spent on certificates on a date, at that date's price.
type Deposit struct {
	ID          int64
	Date        string
	Amount      money.Kopecks
	Price       money.PriceE4
	PriceSource Source
	Note        string
}

// Reconciliation: the actual numbers from the Inzhur cabinet on a date.
type Reconciliation struct {
	ID           int64
	Date         string
	Certificates int64
	Cash         money.Kopecks
	HasCash      bool // false = cash wasn't checked, keep the calculated one
	Note         string
}

// Member is a user whose holding is shown: the viewer, or each member of
// the viewer's group in the group view.
type Member struct {
	ID       int64
	Username string
}

// Settings of one user for one fund.
type Settings struct {
	AutoReinvest bool // dividends buy new certificates instead of going to the card
}
