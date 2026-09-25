package deposits

import (
	"finance/internal/modules/common/access"
	"finance/internal/modules/common/money"
	"finance/internal/modules/common/web"
)

// DepositRow is one deposit with its calculation, as shown on a card.
type DepositRow struct {
	Deposit     Deposit
	Calculation DepositCalculation
}

// DepositsPage is everything the deposits tab shows.
type DepositsPage struct {
	Scope            access.Scope
	GroupName        string
	Today            string
	ActiveDeposits   []DepositRow
	ArchivedCount    int            // matured + closed early
	ActivePrincipal  money.Kopecks  // active deposits, today
	InterestSoFar    InterestTotals // all deposits, posted so far
	InterestFullTerm InterestTotals // active deposits, whole term
	NewDepositForm   DepositFormView
}

// DepositFormView is the deposit form with everything it needs to render.
type DepositFormView struct {
	Form      DepositForm
	Errors    web.FieldErrors
	GroupName string // "" = the user has no group: no "shared" checkbox
	Action    string // "/deposits" to create, "/deposits/{id}" to edit
}

// BuildDepositsPage calculates every deposit and the page totals.
func BuildDepositsPage(deposits []Deposit, viewer access.Viewer, scope access.Scope, today string) DepositsPage {
	page := DepositsPage{Scope: scope, GroupName: viewer.GroupName, Today: today}
	for _, deposit := range deposits {
		calculation := CalculateDeposit(deposit, today)
		page.InterestSoFar.Add(calculation.InterestSoFar)
		if calculation.Status != StatusActive {
			page.ArchivedCount++
			continue
		}
		page.ActiveDeposits = append(page.ActiveDeposits, DepositRow{Deposit: deposit, Calculation: calculation})
		page.ActivePrincipal += calculation.Principal
		page.InterestFullTerm.Add(calculation.InterestFullTerm)
	}
	return page
}

// StatementFilter narrows the statement table to one kind of line.
type StatementFilter string

const (
	FilterAll      StatementFilter = ""
	FilterTopUps   StatementFilter = "topups"
	FilterInterest StatementFilter = "interest"
	FilterPayouts  StatementFilter = "payouts"
)

// statementFilters in display order.
var statementFilters = []struct {
	Filter StatementFilter
	Label  string
}{
	{FilterAll, "Усі"}, {FilterTopUps, "Поповнення"}, {FilterInterest, "Нарахування й податки"}, {FilterPayouts, "Виплати"},
}

// ParseStatementFilter accepts only known filters (anything else → all).
func ParseStatementFilter(value string) StatementFilter {
	for _, option := range statementFilters {
		if string(option.Filter) == value {
			return option.Filter
		}
	}
	return FilterAll
}

// Shows reports whether an entry passes the filter.
func (f StatementFilter) Shows(entry StatementEntry) bool {
	switch f {
	case FilterTopUps:
		return entry.Kind == EntryTopUp || entry.Kind == EntryWithdrawal
	case FilterInterest:
		return entry.Kind == EntryInterest
	case FilterPayouts:
		return entry.Kind == EntryPayout || entry.Kind == EntryCapitalization || entry.Kind == EntryReturn || entry.Kind == EntryEarlyClosing
	}
	return true
}

// DepositPage is the page of one deposit: summary, statement, operations.
type DepositPage struct {
	Deposit          Deposit
	Calculation      DepositCalculation
	Today            string
	Filter           StatementFilter
	OperationForm    OperationForm
	EarlyClosingForm EarlyClosingForm
	Errors           web.FieldErrors // of the operation or the closing form
	EditForm         DepositFormView
}

// statementPart returns past (or projected) entries passing the filter.
func (p DepositPage) statementPart(past bool) []StatementEntry {
	var entries []StatementEntry
	for _, entry := range p.Calculation.Statement {
		if entry.IsPast == past && p.Filter.Shows(entry) {
			entries = append(entries, entry)
		}
	}
	return entries
}
