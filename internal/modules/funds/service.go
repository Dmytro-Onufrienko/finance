package funds

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"finance/internal/modules/common/access"
	"finance/internal/modules/common/dates"
	"finance/internal/modules/common/finmath"
	"finance/internal/modules/common/money"
	"finance/internal/modules/common/ui"
	"finance/internal/modules/common/web"
)

// Path is the fund's page: /inzhur/reit for "inzhur_reit".
func (f Fund) Path() string { return "/inzhur/" + strings.TrimPrefix(f.Code, "inzhur_") }

// FundCodeFromSlug is the reverse of Path: "reit" → "inzhur_reit".
func FundCodeFromSlug(slug string) string { return "inzhur_" + slug }

// FundData is everything a fund page is built from.
type FundData struct {
	Fund      Fund
	Viewer    access.Viewer
	Scope     access.Scope
	Members   []Member          // whose holdings are summed: the viewer, or the group
	Holdings  map[int64]Holding // by member
	Prices    []Price           // oldest first
	Dividends []Dividend
	PriceRun  *FetchRun // the newest price collection, nil = none yet
}

// LoadFundData reads the fund's prices and dividends and the holdings to show.
func (r *Repository) LoadFundData(ctx context.Context, fund Fund, viewer access.Viewer, scope access.Scope) (FundData, error) {
	data := FundData{Fund: fund, Viewer: viewer, Scope: scope, Holdings: map[int64]Holding{}}
	var err error
	if data.Prices, err = r.Prices(ctx, fund.ID); err != nil {
		return data, err
	}
	if data.Dividends, err = r.Dividends(ctx, fund.ID); err != nil {
		return data, err
	}
	if run, err := r.LastRun(ctx, fund.ID, FetchPrice); err == nil {
		data.PriceRun = &run
	} else if !errors.Is(err, ErrNotFound) {
		return data, err
	}
	data.Members = []Member{{ID: viewer.UserID}}
	if scope == access.ScopeShared && viewer.InGroup() {
		if data.Members, err = r.GroupMembers(ctx, viewer.GroupID); err != nil {
			return data, err
		}
	}
	for _, member := range data.Members {
		if data.Holdings[member.ID], err = r.Holding(ctx, member.ID, fund, data.Prices, data.Dividends); err != nil {
			return data, err
		}
	}
	return data, nil
}

// FundSummary is one fund's totals for the Overview.
type FundSummary struct {
	Fund    Fund
	Summary Summary
}

// Summaries of every active fund in the viewer's scope (the Overview).
func (r *Repository) Summaries(ctx context.Context, viewer access.Viewer, scope access.Scope, today string) ([]FundSummary, error) {
	funds, err := r.ActiveFunds(ctx)
	if err != nil {
		return nil, err
	}
	summaries := make([]FundSummary, 0, len(funds))
	for _, fund := range funds {
		data, err := r.LoadFundData(ctx, fund, viewer, scope)
		if err != nil {
			return nil, err
		}
		calculations := make([]Calculation, 0, len(data.Members))
		for _, member := range data.Members {
			calculations = append(calculations, Calculate(data.Holdings[member.ID], today))
		}
		summaries = append(summaries, FundSummary{Fund: fund, Summary: Summarize(calculations, data.Dividends)})
	}
	return summaries, nil
}

// Summary is what the cards show: one holding, or the group's summed.
type Summary struct {
	Invested             money.Kopecks
	Value                money.Kopecks
	Profit               money.Kopecks
	PriceGain            money.Kopecks
	DividendsNet         money.Kopecks
	PaidToCard           money.Kopecks
	Cash                 money.Kopecks
	Certificates         int64
	AverageBuyPrice      money.PriceE4
	Yield                float64
	HasYield             bool
	Valuation            *Valuation
	NextDividend         *ExpectedDividend
	MissingDividends     []string
	ReinvestApproximated []string
	History              []ValuePoint
	Dividends            []DividendRow // newest first
}

func (s Summary) ProfitRatio() float64 {
	if s.Invested == 0 {
		return 0
	}
	return float64(s.Profit) / float64(s.Invested)
}

// DividendRow is one month of the dividend history.
type DividendRow struct {
	Dividend     Dividend
	Certificates int64 // held on the record date
	Net          money.Kopecks
	Reinvested   money.Kopecks
	PaidToCard   money.Kopecks
}

// Summarize adds up the holdings' calculations.
func Summarize(calculations []Calculation, dividends []Dividend) Summary {
	var summary Summary
	var flows []finmath.Flow
	var boughtCostE4, boughtCertificates int64
	rows := map[string]*DividendRow{}
	for _, calculation := range calculations {
		summary.Invested += calculation.Invested
		summary.Value += calculation.Value
		summary.Profit += calculation.Profit
		summary.PriceGain += calculation.PriceGain
		summary.DividendsNet += calculation.DividendsNet
		summary.PaidToCard += calculation.PaidToCard
		summary.Cash += calculation.Cash
		summary.Certificates += calculation.Certificates
		boughtCostE4 += int64(calculation.AverageBuyPrice) * calculation.BoughtCertificates
		boughtCertificates += calculation.BoughtCertificates
		flows = append(flows, calculation.Cashflows...)
		if calculation.Valuation != nil && (summary.Valuation == nil || calculation.Valuation.Date > summary.Valuation.Date) {
			summary.Valuation = calculation.Valuation
		}
		summary.NextDividend = addExpected(summary.NextDividend, calculation.NextDividend)
		summary.MissingDividends = append(summary.MissingDividends, calculation.MissingDividends...)
		summary.ReinvestApproximated = append(summary.ReinvestApproximated, calculation.ReinvestApproximated...)
		for _, payment := range calculation.Dividends {
			row := rows[payment.Period]
			if row == nil {
				row = &DividendRow{}
				rows[payment.Period] = row
			}
			row.Certificates += payment.CertificatesAtRecord
			row.Net += payment.Net
			if payment.Reinvested {
				row.Reinvested += payment.Net
			} else {
				row.PaidToCard += payment.Net
			}
		}
	}
	if boughtCertificates > 0 {
		summary.AverageBuyPrice = money.PriceE4(divideHalfUp(boughtCostE4, boughtCertificates))
	}
	summary.Yield, summary.HasYield = finmath.XIRR(flows)
	summary.MissingDividends = sortedUnique(summary.MissingDividends)
	summary.ReinvestApproximated = sortedUnique(summary.ReinvestApproximated)
	summary.History = sumHistories(calculations)
	for _, dividend := range slices.Backward(dividends) {
		if row := rows[dividend.Period]; row != nil {
			row.Dividend = dividend
			summary.Dividends = append(summary.Dividends, *row)
		}
	}
	return summary
}

func addExpected(total, next *ExpectedDividend) *ExpectedDividend {
	switch {
	case next == nil:
		return total
	case total == nil:
		copied := *next
		return &copied
	}
	total.Certificates += next.Certificates
	total.Net += next.Net
	total.IsEstimate = total.IsEstimate || next.IsEstimate
	return total
}

// sumHistories adds the holdings' value lines: on each date every holding
// counts with its latest point (zero before its first).
func sumHistories(calculations []Calculation) []ValuePoint {
	var days []string
	for _, calculation := range calculations {
		for _, point := range calculation.History {
			days = append(days, point.Date)
		}
	}
	days = sortedUnique(days)
	total := make([]ValuePoint, len(days))
	for i, day := range days {
		total[i].Date = day
		for _, calculation := range calculations {
			index, found := slices.BinarySearchFunc(calculation.History, day, func(p ValuePoint, day string) int { return cmp.Compare(p.Date, day) })
			if !found {
				index--
			}
			if index >= 0 {
				total[i].Invested += calculation.History[index].Invested
				total[i].Value += calculation.History[index].Value
			}
		}
	}
	return total
}

func sortedUnique(values []string) []string {
	slices.Sort(values)
	return slices.Compact(values)
}

// FundPage is the fund tab.
type FundPage struct {
	Fund      Fund
	Scope     access.Scope
	GroupName string
	Members   []Member
	Today     string
	Summary   Summary

	LatestPrice     *Price
	PriceIssue      string    // "" = prices are fine
	SuspiciousPrice *FetchRun // a price jump waiting for confirmation

	// The viewer's own holding: only they see and change it.
	Deposits        []DepositRow // newest first
	Settings        Settings
	Reconciliations []Reconciliation

	ValueChart    *ui.ChartData
	DividendChart *ui.ChartData
	PriceChart    *ui.ChartData

	DepositForm        FormView[DepositForm]
	PriceForm          FormView[PriceForm]
	DividendForm       FormView[DividendForm]
	ReconciliationForm FormView[ReconciliationForm]
}

// IsGroupView: the cards and charts sum up the group's holdings.
func (p FundPage) IsGroupView() bool { return len(p.Members) > 1 }

// FormView is a form with its errors.
type FormView[F any] struct {
	Form   F
	Errors web.FieldErrors
}

// DepositRow is a deposit with the certificates it bought.
type DepositRow struct {
	Deposit      Deposit
	Certificates int64
}

// BuildFundPage calculates every holding up to today and prepares the page.
func BuildFundPage(data FundData, now time.Time) FundPage {
	today := now.Format(dates.Layout)
	page := FundPage{Fund: data.Fund, Scope: data.Scope, GroupName: data.Viewer.GroupName, Members: data.Members, Today: today}
	calculations := make([]Calculation, 0, len(data.Members))
	var own Calculation
	for _, member := range data.Members {
		calculation := Calculate(data.Holdings[member.ID], today)
		calculations = append(calculations, calculation)
		if member.ID == data.Viewer.UserID {
			own = calculation
		}
	}
	page.Summary = Summarize(calculations, data.Dividends)

	ownHolding := data.Holdings[data.Viewer.UserID]
	page.Settings, page.Reconciliations = ownHolding.Settings, ownHolding.Reconciliations
	bought := map[int64]int64{}
	for _, event := range own.Events {
		if event.Kind == EventDeposit {
			bought[event.DepositID] = event.Certificates
		}
	}
	for _, deposit := range slices.Backward(ownHolding.Deposits) {
		page.Deposits = append(page.Deposits, DepositRow{Deposit: deposit, Certificates: bought[deposit.ID]})
	}

	if len(data.Prices) > 0 {
		page.LatestPrice = &data.Prices[len(data.Prices)-1]
	}
	page.PriceIssue, page.SuspiciousPrice = priceStatus(data, page.LatestPrice, today, now.Location())
	page.ValueChart = valueChart(page.Summary.History)
	page.DividendChart = dividendChart(page.Summary.Dividends)
	page.PriceChart = priceChart(data.Prices)

	page.DepositForm.Form = NewDepositForm(today)
	page.PriceForm.Form = PriceForm{Date: today}
	page.DividendForm.Form = DividendForm{Period: previousPeriod(today[:7])}
	page.ReconciliationForm.Form = NewReconciliationForm(today)
	return page
}

// priceStatus: what's wrong with the prices, if anything.
func priceStatus(data FundData, latest *Price, today string, location *time.Location) (issue string, suspicious *FetchRun) {
	run := data.PriceRun
	since := ""
	if latest != nil {
		since = " з " + dates.Format(latest.Date)
	}
	switch {
	case run != nil && run.Status == FetchSuspicious:
		runDate := run.StartedAt.In(location).Format(dates.Layout)
		if latest == nil || latest.Date < runDate {
			return "", run
		}
	case run != nil && (run.Status == FetchParseError || run.Status == FetchHTTPError):
		return "Ціну не вдалося оновити" + since + ": " + truncate(run.Message, 200), nil
	}
	switch {
	case latest == nil:
		return "Ціни фонду ще немає — вартість рахується за ціною останнього поповнення.", nil
	case dates.DaysBetween(latest.Date, today) > maxPriceAge:
		return "Ціна не оновлювалась" + since + ".", nil
	}
	return "", nil
}

func valueChart(history []ValuePoint) *ui.ChartData {
	if len(history) < 2 {
		return nil
	}
	chart := &ui.ChartData{Unit: "₴", FitYAxis: true, Step: true, Series: []ui.ChartSeries{{Name: "Вартість"}, {Name: "Вкладено"}}}
	for _, point := range history {
		chart.Labels = append(chart.Labels, dates.Format(point.Date))
		chart.Series[0].Values = append(chart.Series[0].Values, point.Value.Hryvnias())
		chart.Series[1].Values = append(chart.Series[1].Values, point.Invested.Hryvnias())
	}
	return chart
}

func dividendChart(rows []DividendRow) *ui.ChartData {
	if len(rows) == 0 {
		return nil
	}
	chart := &ui.ChartData{Unit: "₴", Stacked: true, Series: []ui.ChartSeries{{Name: "Реінвестовано"}, {Name: "На картку"}}}
	for _, row := range slices.Backward(rows) {
		chart.Labels = append(chart.Labels, dates.MonthLabel(row.Dividend.Period))
		chart.Series[0].Values = append(chart.Series[0].Values, row.Reinvested.Hryvnias())
		chart.Series[1].Values = append(chart.Series[1].Values, row.PaidToCard.Hryvnias())
	}
	return chart
}

func priceChart(prices []Price) *ui.ChartData {
	if len(prices) < 2 {
		return nil
	}
	chart := &ui.ChartData{Unit: "₴", FitYAxis: true, Series: []ui.ChartSeries{{Name: "ВЧА"}, {Name: "Ціна купівлі"}}}
	for _, price := range prices {
		chart.Labels = append(chart.Labels, dates.Format(price.Date))
		chart.Series[0].Values = append(chart.Series[0].Values, price.NAV.Hryvnias())
		chart.Series[1].Values = append(chart.Series[1].Values, price.BuyPrice.Hryvnias())
	}
	return chart
}

// periodLabel: "2026-08" → "серпень 2026".
func periodLabel(period string) string {
	month, _ := strconv.Atoi(period[5:])
	return monthNominative[month-1] + " " + period[:4]
}

var monthNominative = [...]string{
	"січень", "лютий", "березень", "квітень", "травень", "червень",
	"липень", "серпень", "вересень", "жовтень", "листопад", "грудень",
}

// periodList: "серпень 2026, вересень 2026".
func periodList(periods []string) string {
	labels := make([]string, len(periods))
	for i, period := range periods {
		labels[i] = periodLabel(period)
	}
	return strings.Join(labels, ", ")
}
