package handlers

import (
	"net/http"
	"time"

	"finance/internal/core/security"
	"finance/internal/bonds"
	"finance/internal/modules/common/web"
	"finance/internal/modules/common/ui"
	"finance/internal/views/pages"
)

// Bonds is the ОВДП tab: summary, payouts chart and active lots.
func (h *Handlers) Bonds(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := security.UserFrom(ctx)
	scope := web.ScopeFrom(ctx)
	lots, err := bonds.ListLots(ctx, h.DB, bonds.Viewer{UserID: u.ID, GroupID: u.GroupID}, bonds.Scope(scope))
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	now := time.Now().In(h.Cfg.Location)
	d := bondsData(lots, now, scope == web.ScopeShared, u.GroupName)
	if d.Form, err = h.emptyLotForm(r); err != nil {
		h.serverError(w, r, err)
		return
	}
	h.render(w, r, http.StatusOK, pages.Bonds(d))
}

func bondsData(lots []bonds.Lot, now time.Time, shared bool, groupName string) pages.BondsData {
	today := now.Format("2006-01-02")
	d := pages.BondsData{Shared: shared, GroupName: groupName, Today: today}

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

// months buckets future amounts by calendar month for the next n months.
type months struct {
	keys []string
	idx  map[string]int
}

func nextMonths(now time.Time, n int) months {
	first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	m := months{idx: map[string]int{}}
	for i := range n {
		k := first.AddDate(0, i, 0).Format("2006-01")
		m.keys = append(m.keys, k)
		m.idx[k] = i
	}
	return m
}

// add puts v into its month's slot of series (dates outside the window are ignored).
func (m months) add(series []int64, date string, v int64) bool {
	i, ok := m.idx[date[:7]]
	if ok {
		series[i] += v
	}
	return ok && v != 0
}

// chart builds display-only hryvnia series; nil when everything is zero.
func (m months) chart(names []string, series ...[]int64) *ui.ChartData {
	var has bool
	c := &ui.ChartData{Unit: "₴"}
	for _, k := range m.keys {
		c.Labels = append(c.Labels, web.MonthLabel(k))
	}
	for i, s := range series {
		vals := make([]float64, len(s))
		for j, k := range s {
			vals[j] = float64(k) / 100
			has = has || k != 0
		}
		c.Series = append(c.Series, ui.ChartSeries{Name: names[i], Values: vals})
	}
	if !has {
		return nil
	}
	return c
}

// upcomingByMonth: future bond coupons and redemptions per month.
func upcomingByMonth(sums []bonds.Summary, now time.Time, n int) *ui.ChartData {
	m := nextMonths(now, n)
	coupons, principal := make([]int64, n), make([]int64, n)
	for _, s := range sums {
		for _, f := range s.Flows {
			if !f.IsReceived {
				m.add(coupons, f.Date, f.Coupon)
				m.add(principal, f.Date, f.Principal)
			}
		}
	}
	return m.chart([]string{"Купони", "Погашення"}, coupons, principal)
}
