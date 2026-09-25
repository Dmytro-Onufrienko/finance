// Package deposits is the bank-deposit module: deposits, their top-ups and
// withdrawals, and the interest statement calculated exactly as the bank does.
//
// Files:
//
//	models.go             domain types
//	calculator.go         the interest statement (reproduces a monobank statement to the kopeck)
//	repository.go         SQL
//	schemas.go            forms and their validation
//	service.go            page data
//	router.go             routes and HTTP handlers
//	*_page.templ          pages; other .templ files are their components
package deposits

import "finance/internal/modules/common/money"

// InterestMode is what happens with the interest after tax.
type InterestMode string

const (
	InterestPaidMonthly InterestMode = "payout"     // to the card on each payout day
	InterestCapitalized InterestMode = "capitalize" // added to the deposit
	InterestAtEnd       InterestMode = "end"        // paid together with the deposit at the end
)

// DepositStatus is derived from dates, never stored.
type DepositStatus string

const (
	StatusActive      DepositStatus = "active"
	StatusMatured     DepositStatus = "matured"
	StatusClosedEarly DepositStatus = "closed"
)

// Operation is money the user put in (amount > 0) or took out (amount < 0).
// The earliest operation is the opening of the deposit.
type Operation struct {
	ID     int64
	Date   string
	Amount money.Kopecks
}

// Deposit is one bank deposit.
type Deposit struct {
	ID               int64
	OwnerID          int64
	OwnerName        string
	GroupID          int64 // 0 = personal
	Bank             string
	Name             string // e.g. the contract number
	Rate             money.BasisPoints
	OpenDate         string
	EndDate          string
	InterestMode     InterestMode
	IncomeTaxRate    money.BasisPoints // ПДФО, 18%
	MilitaryLevyRate money.BasisPoints // військовий збір, 5%
	// Automatic monthly top-up (optional): amount on the given day of month.
	AutoTopUpAmount money.Kopecks // 0 = none
	AutoTopUpDay    int
	AutoTopUpFrom   string
	ClosedEarlyOn   string        // "" = not closed early
	ClosedAmount    money.Kopecks // everything received when closed early
	Note            string
	Operations      []Operation // sorted by date
}

// HasAutoTopUp reports whether a monthly top-up is set up.
func (d Deposit) HasAutoTopUp() bool { return d.AutoTopUpAmount > 0 && d.AutoTopUpFrom != "" }

// IsClosedEarly reports whether the deposit was closed before its end date.
func (d Deposit) IsClosedEarly() bool { return d.ClosedEarlyOn != "" }

// DepositInput is a validated deposit form, ready to be stored.
type DepositInput struct {
	Bank             string
	Name             string
	Rate             money.BasisPoints
	OpenDate         string
	EndDate          string
	OpeningAmount    money.Kopecks
	InterestMode     InterestMode
	IncomeTaxRate    money.BasisPoints
	MilitaryLevyRate money.BasisPoints
	AutoTopUpAmount  money.Kopecks // 0 = none
	AutoTopUpDay     int
	AutoTopUpFrom    string
	Shared           bool
	Note             string
}
