package deposits

import (
	"math/big"
	"slices"
	"strings"
	"time"

	"finance/internal/modules/common/dates"
	"finance/internal/modules/common/finmath"
	"finance/internal/modules/common/money"
)

// The bank's rules, reproduced from a monobank statement to the kopeck
// (TestMonobankStatement checks all 48 interest postings):
//
//   - Interest accrues daily on the principal: principal × rate / days in the
//     year (365 or 366). Money put in on day D earns from D+1.
//   - Interest is posted on the 1st of each month (for the previous month), on
//     the payout day — the day after the monthly anniversary of the opening
//     (opened on the 12th → the 13th) — and on the day after the term ends.
//   - Each posting = the total interest since opening, rounded, minus what was
//     already posted. Fractions of a kopeck carry over instead of being lost.
//   - Income tax and military levy are taken from each posting, rounded half up.

// EntryKind is the type of a statement line.
type EntryKind string

const (
	EntryTopUp          EntryKind = "topup"
	EntryWithdrawal     EntryKind = "withdraw"
	EntryInterest       EntryKind = "accrual" // interest posted, with tax and levy withheld
	EntryPayout         EntryKind = "payout"  // net interest to the card
	EntryCapitalization EntryKind = "capitalize"
	EntryReturn         EntryKind = "return" // the deposit paid back at the end of the term
	EntryEarlyClosing   EntryKind = "close"  // everything received when closed early
)

// StatementEntry is one line of the statement, past or projected.
type StatementEntry struct {
	Date         string
	Kind         EntryKind
	Amount       money.Kopecks // top-up, withdrawal, payout, capitalization, return, closing
	Interest     InterestTotals
	PeriodFrom   string // interest: the accrual period
	PeriodTo     string
	IsOpening    bool  // the first top-up
	IsAutoTopUp  bool  // generated from the automatic top-up setting
	OperationID  int64 // the stored operation this entry comes from; 0 = generated
	BalanceAfter money.Kopecks
	IsPast       bool // Date <= today; later entries are a projection
}

// InterestTotals is gross interest and what was withheld from it.
type InterestTotals struct {
	Gross        money.Kopecks
	IncomeTax    money.Kopecks
	MilitaryLevy money.Kopecks
}

func (t InterestTotals) Net() money.Kopecks      { return t.Gross - t.IncomeTax - t.MilitaryLevy }
func (t InterestTotals) Withheld() money.Kopecks { return t.IncomeTax + t.MilitaryLevy }

// Add sums another total into this one.
func (t *InterestTotals) Add(other InterestTotals) {
	t.Gross += other.Gross
	t.IncomeTax += other.IncomeTax
	t.MilitaryLevy += other.MilitaryLevy
}

// DepositCalculation is everything derived from a deposit as of a date.
type DepositCalculation struct {
	Status           DepositStatus
	Principal        money.Kopecks  // working in the deposit today, incl. capitalized interest
	Contributed      money.Kopecks  // own money put in so far (top-ups − withdrawals)
	InterestSoFar    InterestTotals // posted up to today
	InterestFullTerm InterestTotals // whole term; future auto top-ups included
	PaidToCard       money.Kopecks  // net interest received on the card so far
	ReceivedTotal    money.Kopecks  // everything received so far (interest + money back)
	NextPayout       *StatementEntry
	Statement        []StatementEntry
	NetYield         float64 // effective annual yield after tax (XIRR)
	HasYield         bool
}

// CalculateDeposit builds the statement and totals as of today.
func CalculateDeposit(deposit Deposit, today string) DepositCalculation {
	calculation := DepositCalculation{Status: depositStatus(deposit, today)}
	calculation.Statement = buildStatement(deposit)

	var balance money.Kopecks
	var flows []finmath.Flow
	for i := range calculation.Statement {
		entry := &calculation.Statement[i]
		entry.IsPast = entry.Date <= today
		switch entry.Kind {
		case EntryTopUp:
			balance += entry.Amount
			flows = append(flows, finmath.Flow{Date: entry.Date, Amount: -entry.Amount.Hryvnias()})
		case EntryWithdrawal:
			balance -= entry.Amount
			flows = append(flows, finmath.Flow{Date: entry.Date, Amount: entry.Amount.Hryvnias()})
		case EntryInterest:
			balance += entry.Interest.Net()
			calculation.InterestFullTerm.Add(entry.Interest)
			if entry.IsPast {
				calculation.InterestSoFar.Add(entry.Interest)
			}
		case EntryPayout, EntryReturn, EntryEarlyClosing:
			balance -= entry.Amount
			flows = append(flows, finmath.Flow{Date: entry.Date, Amount: entry.Amount.Hryvnias()})
		}
		if entry.Kind == EntryEarlyClosing {
			balance = 0
		}
		entry.BalanceAfter = balance

		if !entry.IsPast {
			if calculation.NextPayout == nil && (entry.Kind == EntryPayout || entry.Kind == EntryReturn) {
				next := *entry
				calculation.NextPayout = &next
			}
			continue
		}
		switch entry.Kind {
		case EntryTopUp:
			calculation.Contributed += entry.Amount
		case EntryWithdrawal:
			calculation.Contributed -= entry.Amount
		case EntryPayout:
			calculation.PaidToCard += entry.Amount
			calculation.ReceivedTotal += entry.Amount
		case EntryReturn, EntryEarlyClosing:
			calculation.ReceivedTotal += entry.Amount
		}
	}
	calculation.Principal = principalOn(calculation.Statement, today)
	calculation.NetYield, calculation.HasYield = finmath.XIRR(flows)
	return calculation
}

func depositStatus(deposit Deposit, today string) DepositStatus {
	switch {
	case deposit.IsClosedEarly():
		return StatusClosedEarly
	case deposit.EndDate < today:
		return StatusMatured
	default:
		return StatusActive
	}
}

// buildStatement walks the term day by day: applies top-ups, accrues interest,
// posts it on posting days and pays it out, capitalizes or keeps it.
func buildStatement(deposit Deposit) []StatementEntry {
	openDate := dates.Parse(deposit.OpenDate)
	lastInterestDay := dates.Parse(deposit.lastInterestDay())
	finalDay := lastInterestDay.AddDate(0, 0, 1) // last posting, payout and return of the deposit
	if deposit.IsClosedEarly() {
		finalDay = lastInterestDay // the closing amount already includes the rest
	}
	contributions := deposit.contributions(deposit.lastInterestDay())
	yearlyRate := big.NewRat(int64(deposit.Rate), 10000)

	var (
		statement                 []StatementEntry
		principal                 money.Kopecks  // earning interest today
		creditedTomorrow          money.Kopecks  // today's top-ups and withdrawals
		exactInterestSinceOpening = new(big.Rat) // in kopecks
		postedInterest            money.Kopecks
		netInterestNotYetPaid     money.Kopecks
		periodStart               = openDate.AddDate(0, 0, 1)
		nextContribution          int
	)

	postInterest := func(day time.Time) {
		gross := money.Kopecks(money.RoundHalfUp(exactInterestSinceOpening)) - postedInterest
		if gross <= 0 {
			return
		}
		postedInterest += gross
		interest := InterestTotals{
			Gross:        gross,
			IncomeTax:    gross.Percent(deposit.IncomeTaxRate),
			MilitaryLevy: gross.Percent(deposit.MilitaryLevyRate),
		}
		statement = append(statement, StatementEntry{
			Date: day.Format(dates.Layout), Kind: EntryInterest, Interest: interest,
			PeriodFrom: periodStart.Format(dates.Layout), PeriodTo: day.AddDate(0, 0, -1).Format(dates.Layout),
		})
		netInterestNotYetPaid += interest.Net()
		periodStart = day
	}
	releaseInterest := func(day time.Time, kind EntryKind) {
		if netInterestNotYetPaid <= 0 {
			return
		}
		if kind == EntryCapitalization {
			principal += netInterestNotYetPaid
		}
		statement = append(statement, StatementEntry{Date: day.Format(dates.Layout), Kind: kind, Amount: netInterestNotYetPaid})
		netInterestNotYetPaid = 0
	}

	for day := openDate; !day.After(finalDay); day = day.AddDate(0, 0, 1) {
		dayText := day.Format(dates.Layout)
		for nextContribution < len(contributions) && contributions[nextContribution].Date == dayText {
			contribution := contributions[nextContribution]
			statement = append(statement, contribution)
			if contribution.Kind == EntryWithdrawal {
				creditedTomorrow -= contribution.Amount
			} else {
				creditedTomorrow += contribution.Amount
			}
			nextContribution++
		}
		if day.After(openDate) {
			isFinalDay := day.Equal(finalDay)
			isPayoutDay := day.Day() == payoutDayOfMonth(openDate, day)
			if day.Day() == 1 || isPayoutDay || (isFinalDay && !deposit.IsClosedEarly()) {
				postInterest(day) // interest up to yesterday
			}
			switch {
			case isFinalDay && !deposit.IsClosedEarly():
				releaseInterest(day, EntryPayout)
				statement = append(statement, StatementEntry{Date: dayText, Kind: EntryReturn, Amount: principal + creditedTomorrow})
			case isPayoutDay && deposit.InterestMode == InterestPaidMonthly:
				releaseInterest(day, EntryPayout)
			case isPayoutDay && deposit.InterestMode == InterestCapitalized:
				releaseInterest(day, EntryCapitalization)
			}
			if !day.After(lastInterestDay) && principal > 0 {
				dailyInterest := new(big.Rat).Mul(big.NewRat(int64(principal), daysInYear(day)), yearlyRate)
				exactInterestSinceOpening.Add(exactInterestSinceOpening, dailyInterest)
			}
		}
		principal += creditedTomorrow
		creditedTomorrow = 0
	}
	if deposit.IsClosedEarly() {
		statement = append(statement, StatementEntry{Date: deposit.ClosedEarlyOn, Kind: EntryEarlyClosing, Amount: deposit.ClosedAmount})
	}
	return statement
}

// contributions are the stored operations plus the generated automatic
// top-ups, up to the last day, sorted by date.
func (d Deposit) contributions(lastDay string) []StatementEntry {
	var entries []StatementEntry
	for _, operation := range d.Operations {
		if operation.Date > lastDay {
			continue
		}
		entry := StatementEntry{Date: operation.Date, Kind: EntryTopUp, Amount: operation.Amount, OperationID: operation.ID}
		if operation.Amount < 0 {
			entry.Kind, entry.Amount = EntryWithdrawal, -operation.Amount
		}
		entries = append(entries, entry)
	}
	if d.HasAutoTopUp() {
		start := dates.Parse(d.AutoTopUpFrom)
		for month := time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, time.UTC); ; month = month.AddDate(0, 1, 0) {
			day := min(d.AutoTopUpDay, daysInMonth(month))
			date := time.Date(month.Year(), month.Month(), day, 0, 0, 0, 0, time.UTC).Format(dates.Layout)
			if date > lastDay {
				break
			}
			if date >= d.AutoTopUpFrom && date > d.OpenDate {
				entries = append(entries, StatementEntry{Date: date, Kind: EntryTopUp, Amount: d.AutoTopUpAmount, IsAutoTopUp: true})
			}
		}
	}
	slices.SortStableFunc(entries, func(a, b StatementEntry) int { return strings.Compare(a.Date, b.Date) })
	if len(entries) > 0 && entries[0].Kind == EntryTopUp {
		entries[0].IsOpening = true
	}
	return entries
}

// lastInterestDay: interest accrues up to and including this day.
func (d Deposit) lastInterestDay() string {
	if d.IsClosedEarly() && d.ClosedEarlyOn < d.EndDate {
		return d.ClosedEarlyOn
	}
	return d.EndDate
}

// payoutDayOfMonth: the day after the monthly anniversary of the opening,
// clamped to the month length (opened on the 30th → the 31st, or Feb 28).
func payoutDayOfMonth(openDate, month time.Time) int {
	return min(openDate.AddDate(0, 0, 1).Day(), daysInMonth(month))
}

func daysInMonth(month time.Time) int {
	return time.Date(month.Year(), month.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

func daysInYear(day time.Time) int64 {
	if year := day.Year(); year%4 == 0 && (year%100 != 0 || year%400 == 0) {
		return 366
	}
	return 365
}

// principalOn: money working in the deposit on the day (top-ups − withdrawals
// + capitalized interest; zero once paid back).
func principalOn(statement []StatementEntry, day string) money.Kopecks {
	var principal money.Kopecks
	for _, entry := range statement {
		if entry.Date > day {
			break
		}
		switch entry.Kind {
		case EntryTopUp, EntryCapitalization:
			principal += entry.Amount
		case EntryWithdrawal:
			principal -= entry.Amount
		case EntryReturn, EntryEarlyClosing:
			principal = 0
		}
	}
	return principal
}
