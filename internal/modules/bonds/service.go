package bonds

import (
	"context"
	"log/slog"
	"strconv"
	"time"

	"finance/internal/modules/common/access"
	"finance/internal/modules/common/dates"
	"finance/internal/modules/common/ui"
	"finance/internal/modules/common/web"
)

// PurchaseRow is one purchase with its calculation, as shown on a card.
type PurchaseRow struct {
	Purchase    Purchase
	Calculation PurchaseCalculation
}

// PortfolioPage is everything the ОВДП page shows.
type PortfolioPage struct {
	Scope           access.Scope
	GroupName       string
	Today           string
	ActivePurchases []PurchaseRow
	BondCount       int64           // pieces in active purchases
	ArchivedCount   int             // redeemed + sold purchases
	ActiveTotals    PortfolioTotals // active purchases only
	AllTotals       PortfolioTotals // incl. archived: received, reinvested
	PayoutChart     *ui.ChartData   // coupons and redemptions, next 12 months
	PurchaseForm    PurchaseFormView
}

// PurchaseFormView is the purchase form with everything it needs to render.
type PurchaseFormView struct {
	PurchaseID  int64 // 0 = a new purchase
	Form        PurchaseForm
	Errors      web.FieldErrors
	BondsOnSale []Bond
	GroupName   string // "" = the user has no group: no "shared" checkbox
	Today       string
}

const payoutChartMonths = 12

// BuildPortfolioPage calculates every purchase and the page totals.
func BuildPortfolioPage(purchases []Purchase, viewer access.Viewer, scope access.Scope, now time.Time) PortfolioPage {
	today := now.Format(dates.Layout)
	page := PortfolioPage{Scope: scope, GroupName: viewer.GroupName, Today: today}
	chart := ui.NewMonthlyChart(now, payoutChartMonths, "Купони", "Погашення")

	var activePurchases []Purchase
	var activeCalculations, allCalculations []PurchaseCalculation
	for _, purchase := range purchases {
		calculation := CalculatePurchase(purchase, today)
		allCalculations = append(allCalculations, calculation)
		if calculation.Status != StatusActive {
			page.ArchivedCount++
			continue
		}
		activePurchases = append(activePurchases, purchase)
		activeCalculations = append(activeCalculations, calculation)
		page.ActivePurchases = append(page.ActivePurchases, PurchaseRow{Purchase: purchase, Calculation: calculation})
		page.BondCount += purchase.Quantity
		for _, cashflow := range calculation.Cashflows {
			if !cashflow.IsReceived {
				chart.Add(0, cashflow.Date, cashflow.Coupon)
				chart.Add(1, cashflow.Date, cashflow.Principal)
			}
		}
	}
	page.ActiveTotals = CalculatePortfolio(activePurchases, activeCalculations)
	page.AllTotals = CalculatePortfolio(purchases, allCalculations)
	page.PayoutChart = chart.Data()
	return page
}

// SyncFromNBU downloads the NBU list and stores what changed. Run at startup
// and daily; failures are logged and retried the next day.
func SyncFromNBU(ctx context.Context, repository *Repository, log *slog.Logger) {
	bonds, err := FetchFromNBU(ctx, NBUSecuritiesURL)
	if err != nil {
		log.Error("nbu sync", "err", err)
		return
	}
	changed, err := repository.SyncBonds(ctx, bonds, time.Now())
	if err != nil {
		log.Error("nbu sync", "err", err)
		return
	}
	log.Info("nbu sync", "bonds", len(bonds), "changed", changed)
}

// Action is where the form posts: /bonds for a new purchase, /bonds/{id} to edit.
func (view PurchaseFormView) Action() string {
	if view.PurchaseID == 0 {
		return "/bonds"
	}
	return purchasePath(view.PurchaseID)
}

func purchasePath(id int64) string { return "/bonds/" + strconv.FormatInt(id, 10) }
