package handlers

import (
	"net/http"
	"time"

	"finance/internal/core/security"
	"finance/internal/bonds"
	"finance/internal/deposits"
	"finance/internal/modules/common/web"
	"finance/internal/views/pages"
)

// Overview is the dashboard: all asset classes of the current view together.
func (h *Handlers) Overview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := security.UserFrom(ctx)
	shared := web.ScopeFrom(ctx) == web.ScopeShared
	scope := bonds.ScopePersonal
	if shared {
		scope = bonds.ScopeShared
	}
	lots, err := bonds.ListLots(ctx, h.DB, bonds.Viewer{UserID: u.ID, GroupID: u.GroupID}, scope)
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	deps, err := deposits.List(ctx, h.DB, depViewer(r), shared)
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	now := time.Now().In(h.Cfg.Location)
	h.render(w, r, http.StatusOK, pages.Overview(overviewData(lots, deps, now, shared, u.GroupName)))
}

func overviewData(lots []bonds.Lot, deps []deposits.Deposit, now time.Time, shared bool, group string) pages.OverviewData {
	today := now.Format(time.DateOnly)
	d := pages.OverviewData{Shared: shared, GroupName: group}
	m := nextMonths(now, 12)
	coupons, interest, principal := make([]int64, 12), make([]int64, 12), make([]int64, 12)

	var active []bonds.Lot
	var activeSums []bonds.Summary
	for _, l := range lots {
		s := bonds.Summarize(l, today)
		for _, f := range s.Flows {
			if f.IsReceived {
				d.Bonds.CouponsReceived += f.Coupon
			} else if s.Status == bonds.StatusActive {
				d.Bonds.CouponsAhead += f.Coupon
				m.add(coupons, f.Date, f.Coupon)
				m.add(principal, f.Date, f.Principal)
			}
		}
		if s.Status == bonds.StatusActive {
			active = append(active, l)
			activeSums = append(activeSums, s)
		}
	}
	d.Bonds.Portfolio = bonds.Aggregate(active, activeSums)

	for _, dep := range deps {
		s := deposits.Summarize(dep, today)
		d.Deposits.ToDate.Plus(s.ToDate)
		if s.Status != deposits.StatusActive {
			continue
		}
		d.Deposits.Count++
		d.Deposits.Principal += s.Principal
		d.Deposits.Ahead += s.Term.Net() - s.ToDate.Net()
		if s.Next != nil && (d.Deposits.Next == nil || s.Next.Date < d.Deposits.Next.Date) {
			next := *s.Next
			d.Deposits.Next = &next
		}
		for _, e := range s.Events {
			if e.Past {
				continue
			}
			switch e.Kind {
			case deposits.KindPayout, deposits.KindCapitalize:
				m.add(interest, e.Date, e.Amount)
			case deposits.KindReturn:
				m.add(principal, e.Date, e.Amount)
			}
		}
	}
	d.Upcoming = m.chart([]string{"Купони ОВДП", "Проценти депозитів", "Повернення тіла"}, coupons, interest, principal)
	return d
}
