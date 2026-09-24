package handlers

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"finance/internal/auth"
	"finance/internal/deposits"
	"finance/internal/views"
	"finance/internal/views/pages"
)

func depViewer(r *http.Request) deposits.Viewer {
	u := auth.UserFrom(r.Context())
	return deposits.Viewer{UserID: u.ID, GroupID: u.GroupID}
}

// Deposits is the deposits tab.
func (h *Handlers) Deposits(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	shared := views.ScopeFrom(ctx) == views.ScopeShared
	list, err := deposits.List(ctx, h.DB, depViewer(r), shared)
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	today := h.today()
	d := pages.DepositsData{Shared: shared, GroupName: auth.UserFrom(ctx).GroupName, Today: today, Form: h.emptyDepositForm(r)}
	for _, dep := range list {
		s := deposits.Summarize(dep, today)
		d.ToDate.Plus(s.ToDate)
		if s.Status != deposits.StatusActive {
			d.Archived++
			continue
		}
		d.Active = append(d.Active, pages.DepositRow{D: dep, S: s})
		d.Principal += s.Principal
		d.Term.Plus(s.Term)
	}
	h.render(w, r, http.StatusOK, pages.Deposits(d))
}

func (h *Handlers) emptyDepositForm(r *http.Request) pages.DepositFormData {
	u := auth.UserFrom(r.Context())
	today := h.today()
	return pages.DepositFormData{GroupName: u.GroupName, V: pages.DepositFormValues{
		OpenDate: today, EndDate: time.Now().In(h.Cfg.Location).AddDate(1, 0, 0).Format(time.DateOnly),
		Mode: string(deposits.ModePayout), AutoDay: "1", Tax: "18", Levy: "5",
		Shared: u.GroupID != 0 && views.ScopeFrom(r.Context()) == views.ScopeShared,
	}}
}

func (h *Handlers) CreateDeposit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	f := func(k string) string { return strings.TrimSpace(r.PostFormValue(k)) }
	v := pages.DepositFormValues{
		Bank: f("bank"), Name: f("name"), Rate: f("rate"), OpenDate: f("open_date"), EndDate: f("end_date"),
		Amount: f("amount"), Mode: f("mode"), Auto: f("auto") != "", AutoAmount: f("auto_amount"), AutoDay: f("auto_day"),
		Tax: f("tax"), Levy: f("levy"), Shared: f("shared") != "", Note: f("note"),
	}
	in, errs := validateDeposit(v)
	if len(errs) == 0 {
		id, err := deposits.Create(ctx, h.DB, depViewer(r), in)
		switch {
		case errors.Is(err, deposits.ErrNoGroup):
			errs["form"] = err.Error()
		case err != nil:
			h.serverError(w, r, err)
			return
		default:
			h.Log.Info("deposit created", "user_id", auth.UserFrom(ctx).ID, "id", id)
			h.redirect(w, r, "/deposits/"+strconv.FormatInt(id, 10))
			return
		}
	}
	d := pages.DepositFormData{V: v, Errors: errs, GroupName: auth.UserFrom(ctx).GroupName}
	if r.Header.Get("HX-Request") == "true" {
		h.render(w, r, http.StatusUnprocessableEntity, pages.DepositForm(d))
		return
	}
	h.render(w, r, http.StatusUnprocessableEntity, pages.DepositFormPage(d))
}

func validDate(s string) bool { _, err := time.Parse(time.DateOnly, s); return err == nil }

// percentBP parses "16", "16,5" → basis points (1600, 1650), within [0, 100%].
func percentBP(s string) (int64, bool) {
	bp, err := views.ParseMoney(s) // hundredths of a percent = basis points
	return bp, err == nil && bp <= 10000
}

func validateDeposit(v pages.DepositFormValues) (deposits.Input, map[string]string) {
	errs := map[string]string{}
	in := deposits.Input{Bank: v.Bank, Name: v.Name, OpenDate: v.OpenDate, EndDate: v.EndDate, Mode: deposits.Mode(v.Mode), Shared: v.Shared, Note: v.Note}
	if v.Bank == "" || utf8.RuneCountInString(v.Bank) > 64 {
		errs["bank"] = "Оберіть банк"
	}
	if utf8.RuneCountInString(v.Name) > 100 {
		errs["name"] = "Не більше 100 символів"
	}
	if bp, ok := percentBP(v.Rate); !ok || bp == 0 {
		errs["rate"] = "Ставка у відсотках, напр. 16 або 15,5"
	} else {
		in.RateBP = bp
	}
	if a, err := views.ParseMoney(v.Amount); err != nil || a == 0 {
		errs["amount"] = "Вкажіть суму"
	} else {
		in.Amount = a
	}
	if !validDate(v.OpenDate) {
		errs["open_date"] = "Вкажіть дату"
	}
	switch {
	case !validDate(v.EndDate):
		errs["end_date"] = "Вкажіть дату"
	case v.EndDate <= v.OpenDate:
		errs["end_date"] = "Має бути пізніше дати відкриття"
	}
	switch in.Mode {
	case deposits.ModePayout, deposits.ModeCapitalize, deposits.ModeEnd:
	default:
		errs["mode"] = "Оберіть, як виплачуються проценти"
	}
	if v.Auto {
		if a, err := views.ParseMoney(v.AutoAmount); err != nil || a == 0 {
			errs["auto_amount"] = "Вкажіть суму автопоповнення"
		} else {
			in.AutoAmount = a
		}
		if day, err := strconv.Atoi(v.AutoDay); err != nil || day < 1 || day > 31 {
			errs["auto_day"] = "Число від 1 до 31"
		} else {
			in.AutoDay, in.AutoFrom = day, v.OpenDate
		}
	}
	if bp, ok := percentBP(v.Tax); !ok {
		errs["tax"] = "Відсоток, напр. 18"
	} else {
		in.TaxBP = bp
	}
	if bp, ok := percentBP(v.Levy); !ok {
		errs["levy"] = "Відсоток, напр. 5"
	} else {
		in.LevyBP = bp
	}
	if utf8.RuneCountInString(v.Note) > 500 {
		errs["note"] = "Не більше 500 символів"
	}
	return in, errs
}

func (h *Handlers) depositFromURL(w http.ResponseWriter, r *http.Request) (deposits.Deposit, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return deposits.Deposit{}, false
	}
	d, err := deposits.Get(r.Context(), h.DB, depViewer(r), id)
	if errors.Is(err, deposits.ErrNotFound) {
		http.NotFound(w, r)
		return d, false
	}
	if err != nil {
		h.serverError(w, r, err)
		return d, false
	}
	return d, true
}

// Deposit shows one deposit with its bank-style statement.
func (h *Handlers) Deposit(w http.ResponseWriter, r *http.Request) {
	d, ok := h.depositFromURL(w, r)
	if !ok {
		return
	}
	today := h.today()
	h.render(w, r, http.StatusOK, pages.Deposit(pages.DepositPageData{
		D: d, S: deposits.Summarize(d, today), Today: today,
		Op: pages.OpFormValues{Date: today, Kind: "topup"}, Close: pages.OpFormValues{Date: today},
	}))
}

func (h *Handlers) renderDepositErrors(w http.ResponseWriter, r *http.Request, d deposits.Deposit, op, closeV pages.OpFormValues, errs map[string]string) {
	today := h.today()
	if op.Date == "" {
		op = pages.OpFormValues{Date: today, Kind: "topup"}
	}
	if closeV.Date == "" {
		closeV.Date = today
	}
	h.render(w, r, http.StatusUnprocessableEntity, pages.Deposit(pages.DepositPageData{
		D: d, S: deposits.Summarize(d, today), Today: today, Op: op, Close: closeV, Errors: errs,
	}))
}

// AddDepositOp records a manual top-up or withdrawal.
func (h *Handlers) AddDepositOp(w http.ResponseWriter, r *http.Request) {
	d, ok := h.depositFromURL(w, r)
	if !ok {
		return
	}
	v := pages.OpFormValues{Date: r.PostFormValue("date"), Amount: strings.TrimSpace(r.PostFormValue("amount")), Kind: r.PostFormValue("kind")}
	errs := map[string]string{}
	amount, err := views.ParseMoney(v.Amount)
	if err != nil || amount == 0 {
		errs["op_amount"] = "Вкажіть суму"
	}
	switch {
	case !validDate(v.Date):
		errs["op_date"] = "Вкажіть дату"
	case v.Date < d.OpenDate || v.Date > d.EndDate:
		errs["op_date"] = "Дата має бути в межах строку депозиту"
	}
	if v.Kind == "withdraw" {
		amount = -amount
	}
	if len(errs) > 0 {
		h.renderDepositErrors(w, r, d, v, pages.OpFormValues{}, errs)
		return
	}
	if err := deposits.AddOperation(r.Context(), h.DB, depViewer(r), d.ID, v.Date, amount); err != nil {
		h.serverError(w, r, err)
		return
	}
	h.redirect(w, r, "/deposits/"+strconv.FormatInt(d.ID, 10))
}

// CloseDeposit marks the deposit closed early.
func (h *Handlers) CloseDeposit(w http.ResponseWriter, r *http.Request) {
	d, ok := h.depositFromURL(w, r)
	if !ok {
		return
	}
	v := pages.OpFormValues{Date: r.PostFormValue("date"), Amount: strings.TrimSpace(r.PostFormValue("amount"))}
	errs := map[string]string{}
	amount, err := views.ParseMoney(v.Amount)
	if err != nil {
		errs["close_amount"] = "Вкажіть отриману суму"
	}
	switch {
	case !validDate(v.Date):
		errs["close_date"] = "Вкажіть дату"
	case v.Date <= d.OpenDate || v.Date >= d.EndDate:
		errs["close_date"] = "Між відкриттям і закінченням строку"
	}
	if len(errs) > 0 {
		h.renderDepositErrors(w, r, d, pages.OpFormValues{}, v, errs)
		return
	}
	if err := deposits.Close(r.Context(), h.DB, depViewer(r), d.ID, v.Date, amount); err != nil {
		h.serverError(w, r, err)
		return
	}
	h.redirect(w, r, "/deposits/"+strconv.FormatInt(d.ID, 10))
}

func (h *Handlers) DeleteDeposit(w http.ResponseWriter, r *http.Request) {
	d, ok := h.depositFromURL(w, r)
	if !ok {
		return
	}
	if err := deposits.Delete(r.Context(), h.DB, depViewer(r), d.ID); err != nil {
		h.serverError(w, r, err)
		return
	}
	h.Log.Info("deposit deleted", "user_id", auth.UserFrom(r.Context()).ID, "id", d.ID)
	h.redirect(w, r, "/deposits")
}

// redirect after a successful POST: HX-Redirect for htmx, 303 otherwise.
func (h *Handlers) redirect(w http.ResponseWriter, r *http.Request, path string) {
	to := views.URL(r.Context(), path)
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", to)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}
