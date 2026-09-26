package funds

import (
	"cmp"
	"slices"
	"time"

	"finance/internal/modules/common/dates"
	"finance/internal/modules/common/finmath"
	"finance/internal/modules/common/money"
)

// Holding is everything the engine needs for one user and one fund.
type Holding struct {
	Fund            Fund
	Settings        Settings
	Deposits        []Deposit
	Reconciliations []Reconciliation
	Prices          []Price // any order
	Dividends       []Dividend
}

// EventKind is what happened on the account.
type EventKind string

const (
	EventDeposit        EventKind = "deposit"        // money in, certificates bought
	EventReinvest       EventKind = "reinvest"       // a dividend bought certificates
	EventPayout         EventKind = "payout"         // a dividend went to the card
	EventReconciliation EventKind = "reconciliation" // numbers set from the cabinet
)

// Event is one step of the replay, with the account state after it.
type Event struct {
	Date      string
	Kind      EventKind
	DepositID int64
	Amount    money.Kopecks // deposit amount or net dividend
	Price     money.PriceE4 // purchase price; 0 = nothing bought
	// Certificates bought (deposit, reinvest) or the correction (reconciliation).
	Certificates      int64
	CashCorrection    money.Kopecks // reconciliation only
	Dividend          *DividendPayment
	CertificatesAfter int64
	CashAfter         money.Kopecks
	InvestedAfter     money.Kopecks
}

// DividendPayment is one month's dividend for this user.
type DividendPayment struct {
	Period               string
	PayoutDate           string
	CertificatesAtRecord int64
	GrossPerCertificate  money.PriceE4
	Gross                money.Kopecks
	Tax                  money.Kopecks
	Net                  money.Kopecks
	Reinvested           bool
	Source               Source
	SourceURL            string
}

// Valuation is the price the holding is valued at today.
type Valuation struct {
	Date    string
	Price   money.PriceE4
	IsNAV   bool // false: no fund price yet, valued at the last purchase price
	IsStale bool // older than maxPriceAge days
}

// ExpectedDividend is an estimate from the last known rate.
type ExpectedDividend struct {
	Period       string
	PayoutDate   string
	Certificates int64
	Net          money.Kopecks
	IsEstimate   bool // false = the rate is already published
}

// ValuePoint is the holding on a date, for the chart.
type ValuePoint struct {
	Date     string
	Invested money.Kopecks
	Value    money.Kopecks
}

// Calculation is the result of the replay up to today.
type Calculation struct {
	Events       []Event
	Dividends    []DividendPayment // oldest first
	Certificates int64
	Cash         money.Kopecks // on the Inzhur account, not yet in certificates
	Invested     money.Kopecks // sum of deposits
	Valuation    *Valuation    // nil = nothing to value with
	Value        money.Kopecks // certificates × valuation price + cash
	DividendsNet money.Kopecks // after tax: reinvested + paid to the card
	PaidToCard   money.Kopecks
	Profit       money.Kopecks // value + paid to the card − invested
	PriceGain    money.Kopecks // profit − dividends: what the price change earned
	// Average price of all certificates bought (deposits and reinvestment).
	AverageBuyPrice    money.PriceE4
	BoughtCertificates int64
	Yield              float64 // XIRR, annual
	HasYield           bool
	// Money in (−) and out (+) for XIRR, the value today last.
	Cashflows    []finmath.Flow
	NextDividend *ExpectedDividend
	// Months held on the record date whose dividend is due but unknown.
	MissingDividends []string
	// Months reinvested at an approximate price: no ВЧА within maxPriceAge
	// days before the payout, so the last known price was used.
	ReinvestApproximated []string
	History              []ValuePoint
}

// ProfitRatio is profit / invested (display only).
func (c Calculation) ProfitRatio() float64 {
	if c.Invested == 0 {
		return 0
	}
	return float64(c.Profit) / float64(c.Invested)
}

const maxPriceAge = 3 // days; an older valuation price gets a warning

// step is one input of the replay. On the same day deposits go first, then
// dividends, then reconciliations (the cabinet shows the end of the day), and
// the record-date snapshot is taken last.
type step struct {
	date           string
	order          int
	deposit        *Deposit
	dividend       *Dividend
	reconciliation *Reconciliation
	recordPeriod   string
}

const (
	orderDeposit = iota
	orderDividend
	orderReconciliation
	orderRecord
)

// Calculate replays the holding day by day up to today (inclusive).
func Calculate(holding Holding, today string) Calculation {
	prices := slices.SortedFunc(slices.Values(holding.Prices), byDate)
	var purchasePrices []Price // fallback when there's no fund price yet
	for _, deposit := range holding.Deposits {
		purchasePrices = append(purchasePrices, Price{Date: deposit.Date, NAV: deposit.Price})
	}
	slices.SortFunc(purchasePrices, byDate)
	steps := buildSteps(holding, today)

	var calculation Calculation
	var certificates int64
	var cash money.Kopecks
	var boughtCertificates int64
	var boughtCostE4 int64 // exact cost of all purchases, in 1/10000 ₴
	var flows []finmath.Flow
	certificatesOnRecord := map[string]int64{}

	buy := func(price money.PriceE4) int64 {
		count, cost := purchase(cash, price)
		certificates += count
		cash -= cost
		boughtCertificates += count
		boughtCostE4 += count * int64(price)
		return count
	}

	for _, step := range steps {
		switch {
		case step.deposit != nil:
			deposit := step.deposit
			cash += deposit.Amount
			calculation.Invested += deposit.Amount
			bought := buy(deposit.Price)
			flows = append(flows, finmath.Flow{Date: deposit.Date, Amount: -deposit.Amount.Hryvnias()})
			calculation.Events = append(calculation.Events, Event{
				Date: deposit.Date, Kind: EventDeposit, DepositID: deposit.ID, Amount: deposit.Amount,
				Price: deposit.Price, Certificates: bought,
			})

		case step.dividend != nil:
			held, recorded := certificatesOnRecord[step.dividend.Period]
			if !recorded || held == 0 {
				continue
			}
			payment := dividendPayment(*step.dividend, held, holding.Fund.DividendTaxRate)
			payment.Reinvested = holding.Settings.AutoReinvest
			event := Event{Date: step.date, Amount: payment.Net, Kind: EventPayout}
			if payment.Reinvested {
				event.Kind = EventReinvest
				cash += payment.Net
				price, isExact := reinvestPrice(prices, purchasePrices, step.date)
				if !isExact {
					calculation.ReinvestApproximated = append(calculation.ReinvestApproximated, payment.Period)
				}
				event.Price, event.Certificates = price, buy(price)
			} else {
				calculation.PaidToCard += payment.Net
				flows = append(flows, finmath.Flow{Date: step.date, Amount: payment.Net.Hryvnias()})
			}
			calculation.DividendsNet += payment.Net
			calculation.Dividends = append(calculation.Dividends, payment)
			event.Dividend = &payment
			calculation.Events = append(calculation.Events, event)

		case step.reconciliation != nil:
			reconciliation := step.reconciliation
			event := Event{Date: reconciliation.Date, Kind: EventReconciliation, Certificates: reconciliation.Certificates - certificates}
			certificates = reconciliation.Certificates
			if reconciliation.HasCash {
				event.CashCorrection = reconciliation.Cash - cash
				cash = reconciliation.Cash
			}
			calculation.Events = append(calculation.Events, event)

		default:
			certificatesOnRecord[step.recordPeriod] = certificates
			continue
		}
		last := &calculation.Events[len(calculation.Events)-1]
		last.CertificatesAfter, last.CashAfter, last.InvestedAfter = certificates, cash, calculation.Invested
	}
	calculation.Certificates, calculation.Cash, calculation.BoughtCertificates = certificates, cash, boughtCertificates
	if boughtCertificates > 0 {
		calculation.AverageBuyPrice = money.PriceE4(divideHalfUp(boughtCostE4, boughtCertificates))
	}
	calculation.Valuation = valuation(prices, holding.Deposits, today)
	calculation.Value = cash
	if calculation.Valuation != nil {
		calculation.Value += worth(certificates, calculation.Valuation.Price)
	}
	calculation.Profit = calculation.Value + calculation.PaidToCard - calculation.Invested
	calculation.PriceGain = calculation.Profit - calculation.DividendsNet
	if calculation.Value > 0 {
		flows = append(flows, finmath.Flow{Date: today, Amount: calculation.Value.Hryvnias()})
		calculation.Yield, calculation.HasYield = finmath.XIRR(flows)
	}
	calculation.Cashflows = flows
	if holding.Fund.HasDividends {
		calculation.MissingDividends = missingDividends(holding.Dividends, certificatesOnRecord, holding.Fund.DividendDay, today)
		calculation.NextDividend = nextDividend(holding, certificatesOnRecord, certificates, today)
	}
	calculation.History = history(calculation.Events, prices, today)
	return calculation
}

// buildSteps orders deposits, dividends, reconciliations and record dates up
// to today.
func buildSteps(holding Holding, today string) []step {
	var steps []step
	firstDate := today
	for i := range holding.Deposits {
		deposit := &holding.Deposits[i]
		steps = append(steps, step{date: deposit.Date, order: orderDeposit, deposit: deposit})
		firstDate = min(firstDate, deposit.Date)
	}
	for i := range holding.Reconciliations {
		reconciliation := &holding.Reconciliations[i]
		steps = append(steps, step{date: reconciliation.Date, order: orderReconciliation, reconciliation: reconciliation})
		firstDate = min(firstDate, reconciliation.Date)
	}
	if holding.Fund.HasDividends {
		for i := range holding.Dividends {
			dividend := &holding.Dividends[i]
			steps = append(steps, step{date: dividend.PayoutDate, order: orderDividend, dividend: dividend})
		}
		for period := firstDate[:7]; period <= today[:7]; period = nextPeriod(period) {
			steps = append(steps, step{date: RecordDate(period), order: orderRecord, recordPeriod: period})
		}
	}
	steps = slices.DeleteFunc(steps, func(s step) bool { return s.date > today })
	slices.SortStableFunc(steps, func(a, b step) int {
		return cmp.Or(cmp.Compare(a.date, b.date), cmp.Compare(a.order, b.order))
	})
	return steps
}

// purchase buys as many whole certificates as the cash covers. The cost is
// rounded half up to the kopeck; it never exceeds the cash.
func purchase(cash money.Kopecks, price money.PriceE4) (count int64, cost money.Kopecks) {
	if price <= 0 || cash <= 0 {
		return 0, 0
	}
	count = int64(cash) * 100 / int64(price)
	return count, money.Kopecks(divideHalfUp(count*int64(price), 100))
}

// worth is certificates × price, rounded half up to the kopeck.
func worth(certificates int64, price money.PriceE4) money.Kopecks {
	return money.Kopecks(divideHalfUp(certificates*int64(price), 100))
}

// dividendPayment: gross = certificates × rate, rounded down to the kopeck;
// tax is withheld from the gross and rounded half up (like in the deposits).
func dividendPayment(dividend Dividend, certificates int64, taxRate money.BasisPoints) DividendPayment {
	gross := money.Kopecks(certificates * int64(dividend.GrossPerCertificate) / 100)
	tax := gross.Percent(taxRate)
	return DividendPayment{
		Period: dividend.Period, PayoutDate: dividend.PayoutDate, CertificatesAtRecord: certificates,
		GrossPerCertificate: dividend.GrossPerCertificate, Gross: gross, Tax: tax, Net: gross - tax,
		Source: dividend.Source, SourceURL: dividend.SourceURL,
	}
}

// reinvestPrice is the ВЧА on the payout day (or a few days before). Before
// the fund prices were collected there is none: then the latest known price —
// a fund price or a purchase price — stands in, and isExact is false.
func reinvestPrice(sortedPrices, sortedPurchasePrices []Price, date string) (price money.PriceE4, isExact bool) {
	fundPrice, hasFundPrice := priceOn(sortedPrices, date)
	if hasFundPrice && dates.DaysBetween(fundPrice.Date, date) <= maxPriceAge {
		return fundPrice.NAV, true
	}
	purchasePrice, hasPurchasePrice := priceOn(sortedPurchasePrices, date)
	switch {
	case hasFundPrice && (!hasPurchasePrice || fundPrice.Date >= purchasePrice.Date):
		return fundPrice.NAV, false
	case hasPurchasePrice:
		return purchasePrice.NAV, false
	}
	return 0, false
}

func byDate(a, b Price) int { return cmp.Compare(a.Date, b.Date) }

// priceOn is the latest price on or before the date.
func priceOn(sortedPrices []Price, date string) (Price, bool) {
	index, found := slices.BinarySearchFunc(sortedPrices, date, func(p Price, date string) int { return cmp.Compare(p.Date, date) })
	if found {
		return sortedPrices[index], true
	}
	if index == 0 {
		return Price{}, false
	}
	return sortedPrices[index-1], true
}

// valuation uses the latest ВЧА; with no fund price yet, the last purchase price.
func valuation(sortedPrices []Price, deposits []Deposit, today string) *Valuation {
	if price, found := priceOn(sortedPrices, today); found {
		return &Valuation{Date: price.Date, Price: price.NAV, IsNAV: true, IsStale: dates.DaysBetween(price.Date, today) > maxPriceAge}
	}
	var last *Deposit
	for i := range deposits {
		if deposits[i].Date <= today && (last == nil || deposits[i].Date >= last.Date) {
			last = &deposits[i]
		}
	}
	if last == nil {
		return nil
	}
	return &Valuation{Date: last.Date, Price: last.Price, IsStale: true}
}

// missingDividends: months held on the record date, paid out by today, but
// with no known dividend.
func missingDividends(dividends []Dividend, certificatesOnRecord map[string]int64, dividendDay int, today string) []string {
	known := map[string]bool{}
	for _, dividend := range dividends {
		known[dividend.Period] = true
	}
	var missing []string
	for period, held := range certificatesOnRecord {
		if held > 0 && !known[period] && PayoutDate(period, dividendDay) <= today {
			missing = append(missing, period)
		}
	}
	slices.Sort(missing)
	return missing
}

// nextDividend is the first month whose payout is still ahead: last month's
// (record date passed, payout on the 10th) or this month's. The amount is
// estimated from the latest published rate unless its own rate is known.
func nextDividend(holding Holding, certificatesOnRecord map[string]int64, certificatesNow int64, today string) *ExpectedDividend {
	var latest *Dividend
	byPeriod := map[string]Dividend{}
	for i, dividend := range holding.Dividends {
		byPeriod[dividend.Period] = dividend
		if latest == nil || dividend.Period > latest.Period {
			latest = &holding.Dividends[i]
		}
	}
	for _, period := range []string{previousPeriod(today[:7]), today[:7]} {
		payoutDate := PayoutDate(period, holding.Fund.DividendDay)
		if payoutDate <= today {
			continue
		}
		certificates := certificatesNow
		if RecordDate(period) <= today {
			certificates = certificatesOnRecord[period]
		}
		rate, isKnown := byPeriod[period]
		if !isKnown {
			if latest == nil {
				return nil
			}
			rate = *latest
		}
		if certificates == 0 {
			return nil
		}
		payment := dividendPayment(rate, certificates, holding.Fund.DividendTaxRate)
		return &ExpectedDividend{Period: period, PayoutDate: payoutDate, Certificates: certificates, Net: payment.Net, IsEstimate: !isKnown}
	}
	return nil
}

// history is the value and the money invested on every day something
// changed: an event or a new price.
func history(events []Event, sortedPrices []Price, today string) []ValuePoint {
	if len(events) == 0 {
		return nil
	}
	days := []string{}
	for _, event := range events {
		days = append(days, event.Date)
	}
	for _, price := range sortedPrices {
		if price.Date >= events[0].Date && price.Date <= today {
			days = append(days, price.Date)
		}
	}
	slices.Sort(days)
	days = slices.Compact(days)

	points := make([]ValuePoint, 0, len(days))
	eventIndex := 0
	var state Event
	var lastPurchasePrice money.PriceE4
	for _, day := range days {
		for ; eventIndex < len(events) && events[eventIndex].Date <= day; eventIndex++ {
			state = events[eventIndex]
			if state.Kind == EventDeposit {
				lastPurchasePrice = state.Price
			}
		}
		price := lastPurchasePrice
		if fundPrice, found := priceOn(sortedPrices, day); found {
			price = fundPrice.NAV
		}
		points = append(points, ValuePoint{Date: day, Invested: state.InvestedAfter, Value: worth(state.CertificatesAfter, price) + state.CashAfter})
	}
	return points
}

// RecordDate is the last weekday of the month: who holds certificates at the
// end of it gets the month's dividend.
func RecordDate(period string) string {
	day := dates.Parse(nextPeriod(period)+"-01").AddDate(0, 0, -1)
	for day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
		day = day.AddDate(0, 0, -1)
	}
	return day.Format(dates.Layout)
}

// PayoutDate: the dividend day of the next month, moved to Monday from a weekend.
func PayoutDate(period string, dividendDay int) string {
	first := dates.Parse(nextPeriod(period) + "-01")
	day := first.AddDate(0, 0, dividendDay-1)
	for day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
		day = day.AddDate(0, 0, 1)
	}
	return day.Format(dates.Layout)
}

func nextPeriod(period string) string {
	return dates.Parse(period+"-01").AddDate(0, 1, 0).Format("2006-01")
}

func previousPeriod(period string) string {
	return dates.Parse(period+"-01").AddDate(0, -1, 0).Format("2006-01")
}

// divideHalfUp divides non-negative integers, rounding half up.
func divideHalfUp(numerator, denominator int64) int64 {
	return (2*numerator + denominator) / (2 * denominator)
}
