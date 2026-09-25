// Package deposits models bank deposits: top-ups, daily interest, monthly
// postings with income tax and military levy, payouts/capitalization.
// Money is int64 kopecks; calendar dates are "YYYY-MM-DD".
//
// The algorithm reproduces a monobank deposit statement to the kopeck:
//   - interest accrues daily on the principal: principal × rate / days-in-year
//     (365 or 366); money added on day D earns from D+1;
//   - postings on the 1st of each month (for the previous month) and on the
//     payout day — the day after the monthly anniversary of opening (opened
//     on the 12th → the 13th); on the last day of the term too;
//   - each posting = round(total interest since opening) − already posted,
//     so fractions of a kopeck carry over instead of being lost;
//   - tax and levy are rounded per posting (half up).
package deposits

import (
	"math/big"
	"slices"
	"time"

	"finance/internal/modules/common/finmath"
)

type Mode string

const (
	ModePayout     Mode = "payout"     // interest to the card on each payout day
	ModeCapitalize Mode = "capitalize" // interest added to the principal
	ModeEnd        Mode = "end"        // interest paid at the end of the term
)

type Status string

const (
	StatusActive  Status = "active"
	StatusMatured Status = "matured"
	StatusClosed  Status = "closed" // closed early
)

type Op struct {
	ID     int64
	Date   string
	Amount int64 // > 0 top-up, < 0 withdrawal
}

type Deposit struct {
	ID          int64
	OwnerID     int64
	OwnerName   string
	GroupID     int64 // 0 = personal
	Bank        string
	Name        string
	RateBP      int64
	OpenDate    string
	EndDate     string
	Mode        Mode
	TaxBP       int64
	LevyBP      int64
	AutoAmount  int64 // automatic monthly top-up, 0 = none
	AutoDay     int
	AutoFrom    string
	ClosedAt    string
	CloseAmount int64
	Note        string
	Ops         []Op // manual operations, sorted by date
}

type Kind string

const (
	KindTopUp      Kind = "topup"
	KindWithdraw   Kind = "withdraw"
	KindAccrual    Kind = "accrual"
	KindPayout     Kind = "payout"
	KindCapitalize Kind = "capitalize"
	KindReturn     Kind = "return" // principal back at the end of the term
	KindClose      Kind = "close"  // early closing: everything received
)

// Event is one line of the statement.
type Event struct {
	Date     string
	Kind     Kind
	Amount   int64  // top-up/withdrawal/payout/capitalization/return/close
	Interest int64  // accrual: gross interest
	Tax      int64  // accrual: income tax
	Levy     int64  // accrual: military levy
	From, To string // accrual period
	Auto     bool   // automatic top-up
	Opening  bool   // the first top-up: opening the deposit
	OpID     int64  // stored operation this event comes from (0 = generated)
	Balance  int64  // principal + posted, not yet paid interest
	Past     bool   // Date <= today
}

func (e Event) Net() int64 { return e.Interest - e.Tax - e.Levy }

type Totals struct {
	Interest int64
	Tax      int64
	Levy     int64
}

func (t Totals) Net() int64      { return t.Interest - t.Tax - t.Levy }
func (t Totals) Withheld() int64 { return t.Tax + t.Levy }
func (t *Totals) add(e Event)    { t.Interest += e.Interest; t.Tax += e.Tax; t.Levy += e.Levy }
func (t *Totals) Plus(o Totals)  { t.Interest += o.Interest; t.Tax += o.Tax; t.Levy += o.Levy }

type Summary struct {
	Status      Status
	Principal   int64  // today (incl. capitalized interest)
	Contributed int64  // own money put in so far (top-ups − withdrawals)
	ToDate      Totals // posted up to today
	Term        Totals // whole term (projection; future auto top-ups included)
	PaidOut     int64  // interest received on the card so far
	Received    int64  // everything received so far (interest + principal back)
	Next        *Event // next payout / return
	Events      []Event
	Yield       float64 // net annual yield (XIRR of own money vs. what comes back)
	YieldOK     bool
}

const dateLayout = time.DateOnly

func parse(s string) time.Time  { t, _ := time.Parse(dateLayout, s); return t }
func format(t time.Time) string { return t.Format(dateLayout) }

func daysInYear(t time.Time) int64 {
	if y := t.Year(); y%4 == 0 && (y%100 != 0 || y%400 == 0) {
		return 366
	}
	return 365
}

// payoutDay: the day after the monthly anniversary, clamped to the month length.
func payoutDay(open time.Time, month time.Time) int {
	day := open.AddDate(0, 0, 1).Day()
	last := time.Date(month.Year(), month.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
	return min(day, last)
}

// roundHalfUp converts an exact kopeck amount to whole kopecks.
func roundHalfUp(r *big.Rat) int64 {
	n := new(big.Int).Mul(r.Num(), big.NewInt(2))
	n.Add(n, r.Denom())
	d := new(big.Int).Mul(r.Denom(), big.NewInt(2))
	return new(big.Int).Div(n, d).Int64() // Div is floor division for positive d
}

func pct(amount, bp int64) int64 {
	return roundHalfUp(big.NewRat(amount*bp, 10000))
}

// contributions: manual ops + generated automatic top-ups, up to `last`.
func (d Deposit) contributions(last string) []Event {
	var evs []Event
	for _, o := range d.Ops {
		if o.Date > last {
			continue
		}
		k := KindTopUp
		if o.Amount < 0 {
			k = KindWithdraw
		}
		evs = append(evs, Event{Date: o.Date, Kind: k, Amount: abs(o.Amount), OpID: o.ID})
	}
	if d.AutoAmount > 0 && d.AutoFrom != "" {
		from := parse(d.AutoFrom)
		for m := time.Date(from.Year(), from.Month(), 1, 0, 0, 0, 0, time.UTC); ; m = m.AddDate(0, 1, 0) {
			monthLen := time.Date(m.Year(), m.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
			date := format(time.Date(m.Year(), m.Month(), min(d.AutoDay, monthLen), 0, 0, 0, 0, time.UTC))
			if date > last {
				break
			}
			if date >= d.AutoFrom && date > d.OpenDate {
				evs = append(evs, Event{Date: date, Kind: KindTopUp, Amount: d.AutoAmount, Auto: true})
			}
		}
	}
	slices.SortStableFunc(evs, func(a, b Event) int { return compare(a.Date, b.Date) })
	if len(evs) > 0 && evs[0].Kind == KindTopUp {
		evs[0].Opening = true
	}
	return evs
}

// lastAccrualDay: interest accrues up to and including this day.
func (d Deposit) lastAccrualDay() string {
	if d.ClosedAt != "" && d.ClosedAt < d.EndDate {
		return d.ClosedAt
	}
	return d.EndDate
}

// Summarize builds the statement and totals as of today.
func Summarize(d Deposit, today string) Summary {
	s := Summary{Status: StatusActive}
	switch {
	case d.ClosedAt != "":
		s.Status = StatusClosed
	case d.EndDate < today:
		s.Status = StatusMatured
	}

	open, end := parse(d.OpenDate), parse(d.lastAccrualDay())
	final := end.AddDate(0, 0, 1) // last posting, payout and principal return
	if d.ClosedAt != "" {
		final = end // closed early: the close amount already includes the rest
	}
	contrib := d.contributions(d.lastAccrualDay())

	var (
		events     []Event
		principal  int64          // earning interest today
		pending    int64          // today's top-ups/withdrawals: earn from tomorrow
		cum        = new(big.Rat) // exact interest since opening, kopecks
		posted     int64
		unpaid     int64 // posted net interest not yet paid/capitalized
		periodFrom = open.AddDate(0, 0, 1)
		ci         int // next contribution to apply
	)
	rate := big.NewRat(d.RateBP, 10000)

	post := func(day time.Time) {
		gross := roundHalfUp(cum) - posted
		if gross <= 0 {
			return
		}
		posted += gross
		e := Event{
			Date: format(day), Kind: KindAccrual, Interest: gross,
			Tax: pct(gross, d.TaxBP), Levy: pct(gross, d.LevyBP),
			From: format(periodFrom), To: format(day.AddDate(0, 0, -1)),
		}
		events = append(events, e)
		unpaid += e.Net()
		periodFrom = day
	}
	release := func(day time.Time, kind Kind) {
		if unpaid <= 0 {
			return
		}
		if kind == KindCapitalize {
			principal += unpaid
		}
		events = append(events, Event{Date: format(day), Kind: kind, Amount: unpaid})
		unpaid = 0
	}

	for day := open; !day.After(final); day = day.AddDate(0, 0, 1) {
		ds := format(day)
		for ci < len(contrib) && contrib[ci].Date == ds {
			c := contrib[ci]
			events = append(events, c)
			if c.Kind == KindWithdraw {
				pending -= c.Amount
			} else {
				pending += c.Amount
			}
			ci++
		}
		if day.After(open) {
			isFinal := day.Equal(final)
			isPayout := day.Day() == payoutDay(open, day)
			if day.Day() == 1 || isPayout || (isFinal && d.ClosedAt == "") {
				post(day) // interest up to yesterday
			}
			switch {
			case isFinal && d.ClosedAt == "":
				release(day, KindPayout)
				events = append(events, Event{Date: ds, Kind: KindReturn, Amount: principal + pending})
			case isPayout && d.Mode == ModePayout:
				release(day, KindPayout)
			case isPayout && d.Mode == ModeCapitalize:
				release(day, KindCapitalize)
			}
			if !day.After(end) && principal > 0 {
				cum.Add(cum, new(big.Rat).Mul(big.NewRat(principal, daysInYear(day)), rate))
			}
		}
		principal += pending
		pending = 0
	}
	if d.ClosedAt != "" {
		events = append(events, Event{Date: d.ClosedAt, Kind: KindClose, Amount: d.CloseAmount})
	}

	// running balance, totals, cash flows
	var bal int64
	var flows []finmath.Flow
	for i := range events {
		e := &events[i]
		e.Past = e.Date <= today
		switch e.Kind {
		case KindTopUp:
			bal += e.Amount
			flows = append(flows, finmath.Flow{Date: e.Date, Amount: -float64(e.Amount)})
		case KindWithdraw:
			bal -= e.Amount
			flows = append(flows, finmath.Flow{Date: e.Date, Amount: float64(e.Amount)})
		case KindAccrual:
			bal += e.Net()
			s.Term.add(*e)
			if e.Past {
				s.ToDate.add(*e)
			}
		case KindPayout, KindReturn, KindClose:
			bal -= e.Amount
			flows = append(flows, finmath.Flow{Date: e.Date, Amount: float64(e.Amount)})
		}
		if e.Kind == KindClose {
			bal = 0
		}
		e.Balance = bal
		if e.Past {
			switch e.Kind {
			case KindTopUp:
				s.Contributed += e.Amount
			case KindWithdraw:
				s.Contributed -= e.Amount
			case KindPayout:
				s.PaidOut += e.Amount
				s.Received += e.Amount
			case KindReturn, KindClose:
				s.Received += e.Amount
			}
		} else if s.Next == nil && (e.Kind == KindPayout || e.Kind == KindReturn) {
			next := *e
			s.Next = &next
		}
	}
	s.Events = events
	s.Principal = principalOn(events, today)
	s.Yield, s.YieldOK = finmath.XIRR(flows)
	return s
}

// principalOn: money working in the deposit on `day` (top-ups − withdrawals +
// capitalized interest − returned principal).
func principalOn(events []Event, day string) int64 {
	var p int64
	for _, e := range events {
		if e.Date > day {
			break
		}
		switch e.Kind {
		case KindTopUp, KindCapitalize:
			p += e.Amount
		case KindWithdraw:
			p -= e.Amount
		case KindReturn, KindClose:
			p = 0
		}
	}
	return p
}

func abs(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

func compare(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
