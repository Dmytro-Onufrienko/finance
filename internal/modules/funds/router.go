package funds

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/a-h/templ"
	"github.com/go-chi/chi/v5"

	"finance/internal/modules/common/access"
	"finance/internal/modules/common/app"
	"finance/internal/modules/common/web"
)

// Register adds the fund routes (signed-in users only). /inzhur shows the
// first fund; each fund has its own /inzhur/{fund} (REIT: /inzhur/reit).
func Register(router chi.Router, deps app.Deps) {
	handler := &handler{deps: deps, repository: NewRepository(deps.DB)}
	router.Get("/inzhur", handler.showFirstFund)
	router.Route("/inzhur/{fund}", func(router chi.Router) {
		router.Get("/", handler.showFund)
		router.Post("/deposits", handler.createDeposit)
		router.Get("/deposits/{id}", handler.showDepositForm)
		router.Post("/deposits/{id}", handler.updateDeposit)
		router.Post("/deposits/{id}/delete", handler.deleteDeposit)
		router.Post("/prices", handler.savePrice)
		router.Post("/prices/confirm", handler.confirmPrice)
		router.Post("/dividends", handler.saveDividend)
		router.Post("/settings", handler.saveSettings)
		router.Post("/reconciliations", handler.createReconciliation)
		router.Post("/reconciliations/{id}/delete", handler.deleteReconciliation)
	})
}

type handler struct {
	deps       app.Deps
	repository *Repository
}

func (h *handler) showFirstFund(w http.ResponseWriter, r *http.Request) {
	funds, err := h.repository.ActiveFunds(r.Context())
	if err != nil || len(funds) == 0 {
		h.deps.ServerError(w, r, errors.Join(err, errors.New("no active fund")))
		return
	}
	h.renderPage(w, r, funds[0], http.StatusOK, nil)
}

// showFund: GET /inzhur/{fund}.
func (h *handler) showFund(w http.ResponseWriter, r *http.Request) {
	if fund, found := h.fundFromURL(w, r); found {
		h.renderPage(w, r, fund, http.StatusOK, nil)
	}
}

// renderPage builds the page; change adjusts it (a form with errors).
func (h *handler) renderPage(w http.ResponseWriter, r *http.Request, fund Fund, status int, change func(*FundPage)) {
	ctx := r.Context()
	data, err := h.repository.LoadFundData(ctx, fund, access.ViewerFrom(ctx), access.ScopeFrom(ctx))
	if err != nil {
		h.deps.ServerError(w, r, err)
		return
	}
	page := BuildFundPage(data, h.deps.Now())
	if change != nil {
		change(&page)
	}
	h.deps.Render(w, r, status, FundPageView(page))
}

// formFailed answers a form with errors: htmx swaps the form in place, a
// plain POST gets the whole page with the form filled in.
func (h *handler) formFailed(w http.ResponseWriter, r *http.Request, fund Fund, fragment templ.Component, change func(*FundPage)) {
	if web.IsHTMX(r) {
		h.deps.Render(w, r, http.StatusUnprocessableEntity, fragment)
		return
	}
	h.renderPage(w, r, fund, http.StatusUnprocessableEntity, change)
}

// --- deposits (the viewer's own) ---

func (h *handler) createDeposit(w http.ResponseWriter, r *http.Request) {
	fund, found := h.fundFromURL(w, r)
	if !found {
		return
	}
	ctx := r.Context()
	viewer := access.ViewerFrom(ctx)
	form := ReadDepositForm(r)
	deposit, fieldErrors := form.Validate(h.deps.Today(), h.priceLookup(r, fund))
	if !fieldErrors.Empty() {
		view := FormView[DepositForm]{Form: form, Errors: fieldErrors}
		h.formFailed(w, r, fund, DepositFormFields(fund, 0, view), func(page *FundPage) { page.DepositForm = view })
		return
	}
	if _, err := h.repository.CreateDeposit(ctx, viewer.UserID, fund.ID, deposit); err != nil {
		h.deps.ServerError(w, r, err)
		return
	}
	h.deps.Log.Info("fund deposit created", "user_id", viewer.UserID, "fund", fund.Code)
	h.deps.Redirect(w, r, fund.Path())
}

// showDepositForm: GET /inzhur/{fund}/deposits/{id} — editing one deposit.
func (h *handler) showDepositForm(w http.ResponseWriter, r *http.Request) {
	fund, deposit, found := h.depositFromURL(w, r)
	if found {
		h.deps.Render(w, r, http.StatusOK, DepositEditPage(fund, deposit.ID, FormView[DepositForm]{Form: DepositFormOf(deposit)}))
	}
}

func (h *handler) updateDeposit(w http.ResponseWriter, r *http.Request) {
	fund, existing, found := h.depositFromURL(w, r)
	if !found {
		return
	}
	viewer := access.ViewerFrom(r.Context())
	form := ReadDepositForm(r)
	deposit, fieldErrors := form.Validate(h.deps.Today(), h.priceLookup(r, fund))
	if !fieldErrors.Empty() {
		view := FormView[DepositForm]{Form: form, Errors: fieldErrors}
		if web.IsHTMX(r) {
			h.deps.Render(w, r, http.StatusUnprocessableEntity, DepositFormFields(fund, existing.ID, view))
		} else {
			h.deps.Render(w, r, http.StatusUnprocessableEntity, DepositEditPage(fund, existing.ID, view))
		}
		return
	}
	deposit.ID = existing.ID
	if err := h.repository.UpdateDeposit(r.Context(), viewer.UserID, fund.ID, deposit); err != nil {
		h.deps.ServerError(w, r, err)
		return
	}
	h.deps.Log.Info("fund deposit updated", "user_id", viewer.UserID, "deposit_id", deposit.ID)
	h.deps.Redirect(w, r, fund.Path())
}

func (h *handler) deleteDeposit(w http.ResponseWriter, r *http.Request) {
	fund, deposit, found := h.depositFromURL(w, r)
	if !found {
		return
	}
	viewer := access.ViewerFrom(r.Context())
	if err := h.repository.DeleteDeposit(r.Context(), viewer.UserID, fund.ID, deposit.ID); err != nil {
		h.deps.ServerError(w, r, err)
		return
	}
	h.deps.Log.Info("fund deposit deleted", "user_id", viewer.UserID, "deposit_id", deposit.ID)
	h.deps.Redirect(w, r, fund.Path())
}

// depositFromURL finds the viewer's own deposit; someone else's is a 404.
func (h *handler) depositFromURL(w http.ResponseWriter, r *http.Request) (Fund, Deposit, bool) {
	fund, found := h.fundFromURL(w, r)
	if !found {
		return fund, Deposit{}, false
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return fund, Deposit{}, false
	}
	deposit, err := h.repository.GetDeposit(r.Context(), access.ViewerFrom(r.Context()).UserID, fund.ID, id)
	switch {
	case errors.Is(err, ErrNotFound):
		http.NotFound(w, r)
		return fund, deposit, false
	case err != nil:
		h.deps.ServerError(w, r, err)
		return fund, deposit, false
	}
	return fund, deposit, true
}

func (h *handler) priceLookup(r *http.Request, fund Fund) priceLookup {
	return func(date string) (Price, bool) {
		price, err := h.repository.PriceOn(r.Context(), fund.ID, date)
		return price, err == nil
	}
}

// --- prices and dividends (shared by everyone; manual values win) ---

func (h *handler) savePrice(w http.ResponseWriter, r *http.Request) {
	fund, found := h.fundFromURL(w, r)
	if !found {
		return
	}
	viewer := access.ViewerFrom(r.Context())
	form := ReadPriceForm(r)
	price, fieldErrors := form.Validate(h.deps.Today())
	if !fieldErrors.Empty() {
		view := FormView[PriceForm]{Form: form, Errors: fieldErrors}
		h.formFailed(w, r, fund, PriceFormFields(fund, view), func(page *FundPage) { page.PriceForm = view })
		return
	}
	if err := h.repository.SaveManualPrice(r.Context(), fund.ID, viewer.UserID, price); err != nil {
		h.deps.ServerError(w, r, err)
		return
	}
	h.deps.Log.Info("fund price entered", "user_id", viewer.UserID, "fund", fund.Code, "date", price.Date)
	h.deps.Redirect(w, r, fund.Path())
}

// confirmPrice accepts the suspicious price of the newest collector run.
func (h *handler) confirmPrice(w http.ResponseWriter, r *http.Request) {
	fund, found := h.fundFromURL(w, r)
	if !found {
		return
	}
	ctx := r.Context()
	viewer := access.ViewerFrom(ctx)
	run, err := h.repository.LastRun(ctx, fund.ID, FetchPrice)
	if err != nil || run.Status != FetchSuspicious || strconv.FormatInt(run.ID, 10) != r.PostFormValue(fieldRunID) {
		http.Error(w, "Цю ціну вже оновлено — перезавантажте сторінку", http.StatusConflict)
		return
	}
	price := Price{
		Date: run.StartedAt.In(h.deps.Config.Location).Format("2006-01-02"),
		NAV:  run.Suspicious.NAV, BuyPrice: run.Suspicious.BuyPrice, Source: SourceManual,
	}
	if err := h.repository.SaveManualPrice(ctx, fund.ID, viewer.UserID, price); err != nil {
		h.deps.ServerError(w, r, err)
		return
	}
	h.deps.Log.Info("fund price confirmed", "user_id", viewer.UserID, "fund", fund.Code, "date", price.Date)
	h.deps.Redirect(w, r, fund.Path())
}

func (h *handler) saveDividend(w http.ResponseWriter, r *http.Request) {
	fund, found := h.fundFromURL(w, r)
	if !found {
		return
	}
	viewer := access.ViewerFrom(r.Context())
	form := ReadDividendForm(r)
	dividend, fieldErrors := form.Validate(h.deps.Today())
	if !fieldErrors.Empty() {
		view := FormView[DividendForm]{Form: form, Errors: fieldErrors}
		h.formFailed(w, r, fund, DividendFormFields(fund, view), func(page *FundPage) { page.DividendForm = view })
		return
	}
	if err := h.repository.SaveManualDividend(r.Context(), fund, viewer.UserID, dividend); err != nil {
		h.deps.ServerError(w, r, err)
		return
	}
	h.deps.Log.Info("fund dividend entered", "user_id", viewer.UserID, "fund", fund.Code, "period", dividend.Period)
	h.deps.Redirect(w, r, fund.Path())
}

// --- the viewer's settings and reconciliations ---

func (h *handler) saveSettings(w http.ResponseWriter, r *http.Request) {
	fund, found := h.fundFromURL(w, r)
	if !found {
		return
	}
	viewer := access.ViewerFrom(r.Context())
	settings := Settings{AutoReinvest: r.PostFormValue(fieldAutoReinvest) != ""}
	if err := h.repository.SaveSettings(r.Context(), viewer.UserID, fund.ID, settings); err != nil {
		h.deps.ServerError(w, r, err)
		return
	}
	h.deps.Redirect(w, r, fund.Path())
}

func (h *handler) createReconciliation(w http.ResponseWriter, r *http.Request) {
	fund, found := h.fundFromURL(w, r)
	if !found {
		return
	}
	viewer := access.ViewerFrom(r.Context())
	form := ReadReconciliationForm(r)
	reconciliation, fieldErrors := form.Validate(h.deps.Today())
	if !fieldErrors.Empty() {
		view := FormView[ReconciliationForm]{Form: form, Errors: fieldErrors}
		h.formFailed(w, r, fund, ReconciliationFormFields(fund, view), func(page *FundPage) { page.ReconciliationForm = view })
		return
	}
	if err := h.repository.CreateReconciliation(r.Context(), viewer.UserID, fund.ID, reconciliation); err != nil {
		h.deps.ServerError(w, r, err)
		return
	}
	h.deps.Redirect(w, r, fund.Path())
}

func (h *handler) deleteReconciliation(w http.ResponseWriter, r *http.Request) {
	fund, found := h.fundFromURL(w, r)
	if !found {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	err = h.repository.DeleteReconciliation(r.Context(), access.ViewerFrom(r.Context()).UserID, fund.ID, id)
	switch {
	case errors.Is(err, ErrNotFound):
		http.NotFound(w, r)
	case err != nil:
		h.deps.ServerError(w, r, err)
	default:
		h.deps.Redirect(w, r, fund.Path())
	}
}

func (h *handler) fundFromURL(w http.ResponseWriter, r *http.Request) (Fund, bool) {
	fund, err := h.repository.FundByCode(r.Context(), FundCodeFromSlug(chi.URLParam(r, "fund")))
	switch {
	case errors.Is(err, ErrNotFound):
		http.NotFound(w, r)
		return fund, false
	case err != nil:
		h.deps.ServerError(w, r, err)
		return fund, false
	}
	return fund, true
}
