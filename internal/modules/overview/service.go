// Package overview is the dashboard: every asset class of the chosen scope together.
package overview

import (
	"time"

	"finance/internal/modules/bonds"
	"finance/internal/modules/common/access"
	"finance/internal/modules/common/dates"
	"finance/internal/modules/common/money"
	"finance/internal/modules/common/ui"
	"finance/internal/modules/deposits"
	"finance/internal/modules/funds"
)

// OverviewPage is everything the dashboard shows.
type OverviewPage struct {
	Scope     access.Scope
	GroupName string

	Bonds           bonds.PortfolioTotals // active purchases
	CouponsReceived money.Kopecks         // all purchases, so far
	CouponsAhead    money.Kopecks         // active purchases

	DepositCount     int
	DepositPrincipal money.Kopecks            // active deposits, today
	InterestSoFar    deposits.InterestTotals  // all deposits
	InterestAhead    money.Kopecks            // active: net interest still to come
	NextDepositPay   *deposits.StatementEntry // the soonest one

	Funds []funds.FundSummary // Inzhur funds

	IncomeChart *ui.ChartData
}

const chartMonths = 12

// BuildOverviewPage sums up bonds and deposits and the income of the next months.
func BuildOverviewPage(purchases []bonds.Purchase, depositList []deposits.Deposit, fundSummaries []funds.FundSummary, viewer access.Viewer, scope access.Scope, now time.Time) OverviewPage {
	today := now.Format(dates.Layout)
	page := OverviewPage{Scope: scope, GroupName: viewer.GroupName, Funds: fundSummaries}
	chart := ui.NewMonthlyChart(now, chartMonths, "Купони ОВДП", "Проценти депозитів", "Повернення тіла")
	const coupons, interest, principal = 0, 1, 2

	var activePurchases []bonds.Purchase
	var activeCalculations []bonds.PurchaseCalculation
	for _, purchase := range purchases {
		calculation := bonds.CalculatePurchase(purchase, today)
		isActive := calculation.Status == bonds.StatusActive
		for _, cashflow := range calculation.Cashflows {
			switch {
			case cashflow.IsReceived:
				page.CouponsReceived += cashflow.Coupon
			case isActive:
				page.CouponsAhead += cashflow.Coupon
				chart.Add(coupons, cashflow.Date, cashflow.Coupon)
				chart.Add(principal, cashflow.Date, cashflow.Principal)
			}
		}
		if isActive {
			activePurchases = append(activePurchases, purchase)
			activeCalculations = append(activeCalculations, calculation)
		}
	}
	page.Bonds = bonds.CalculatePortfolio(activePurchases, activeCalculations)

	for _, deposit := range depositList {
		calculation := deposits.CalculateDeposit(deposit, today)
		page.InterestSoFar.Add(calculation.InterestSoFar)
		if calculation.Status != deposits.StatusActive {
			continue
		}
		page.DepositCount++
		page.DepositPrincipal += calculation.Principal
		page.InterestAhead += calculation.InterestFullTerm.Net() - calculation.InterestSoFar.Net()
		if next := calculation.NextPayout; next != nil && (page.NextDepositPay == nil || next.Date < page.NextDepositPay.Date) {
			page.NextDepositPay = next
		}
		for _, entry := range calculation.Statement {
			if entry.IsPast {
				continue
			}
			switch entry.Kind {
			case deposits.EntryPayout, deposits.EntryCapitalization:
				chart.Add(interest, entry.Date, entry.Amount)
			case deposits.EntryReturn:
				chart.Add(principal, entry.Date, entry.Amount)
			}
		}
	}
	page.IncomeChart = chart.Data()
	return page
}

func (p OverviewPage) capitalAtWork() money.Kopecks {
	total := p.Bonds.Invested + p.DepositPrincipal
	for _, fund := range p.Funds {
		total += fund.Summary.Value
	}
	return total
}

func (p OverviewPage) incomeReceived() money.Kopecks {
	total := p.CouponsReceived + p.InterestSoFar.Net()
	for _, fund := range p.Funds {
		total += fund.Summary.DividendsNet
	}
	return total
}
func (p OverviewPage) incomeAhead() money.Kopecks { return p.CouponsAhead + p.InterestAhead }

func (p OverviewPage) subtitle() string {
	if p.Scope == access.ScopeShared {
		return "Спільні активи групи «" + p.GroupName + "»"
	}
	return "Мої особисті активи"
}
