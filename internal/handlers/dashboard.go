package handlers

import (
	"net/http"
	"time"

	"finance/internal/auth"
	"finance/internal/bonds"
	"finance/internal/views"
	"finance/internal/views/components/ui"
	"finance/internal/views/pages"
)

func (h *Handlers) Dashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := auth.UserFrom(ctx)
	scope := views.ScopeFrom(ctx)
	lots, err := bonds.ListLots(ctx, h.DB, bonds.Viewer{UserID: u.ID, GroupID: u.GroupID}, bonds.Scope(scope))
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	now := time.Now().In(h.Cfg.Location)
	d := dashboardData(lots, now, scope == views.ScopeShared, u.GroupName)
	if d.Form, err = h.emptyLotForm(r); err != nil {
		h.serverError(w, r, err)
		return
	}
	h.render(w, r, http.StatusOK, pages.Dashboard(d))
}

func dashboardData(lots []bonds.Lot, now time.Time, shared bool, groupName string) pages.DashboardData {
	today := now.Format("2006-01-02")
	d := pages.DashboardData{Shared: shared, GroupName: groupName, Today: today}

	var active []bonds.Lot
	var activeSums, allSums []bonds.Summary
	for _, l := range lots {
		s := bonds.Summarize(l, today)
		allSums = append(allSums, s)
		if s.Status != bonds.StatusActive {
			d.Archived++
			continue
		}
		active = append(active, l)
		activeSums = append(activeSums, s)
		d.Active = append(d.Active, pages.LotRow{Lot: l, Sum: s})
		d.Bonds += l.Quantity
	}
	d.Now = bonds.Aggregate(active, activeSums)
	d.All = bonds.Aggregate(lots, allSums)
	d.Upcoming = upcomingByMonth(activeSums, now, 12)
	return d
}

// upcomingByMonth sums future payouts per calendar month for the next n months.
// Values are display-only hryvnias for the chart.
func upcomingByMonth(sums []bonds.Summary, now time.Time, n int) *ui.ChartData {
	first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	keys := make([]string, n)
	idx := map[string]int{}
	for i := range n {
		keys[i] = first.AddDate(0, i, 0).Format("2006-01")
		idx[keys[i]] = i
	}
	coupons, principal := make([]int64, n), make([]int64, n)
	var has bool
	for _, s := range sums {
		for _, f := range s.Flows {
			if i, ok := idx[f.Date[:7]]; ok && !f.IsReceived {
				coupons[i] += f.Coupon
				principal[i] += f.Principal
				has = true
			}
		}
	}
	if !has {
		return nil
	}
	c := &ui.ChartData{Unit: "₴"}
	for _, k := range keys {
		c.Labels = append(c.Labels, views.MonthLabel(k))
	}
	toUAH := func(v []int64) []float64 {
		out := make([]float64, len(v))
		for i, k := range v {
			out[i] = float64(k) / 100
		}
		return out
	}
	c.Series = []ui.ChartSeries{{Name: "Купони", Values: toUAH(coupons)}, {Name: "Погашення", Values: toUAH(principal)}}
	return c
}
