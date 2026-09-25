package deposits

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"finance/internal/modules/common/access"
	"finance/internal/modules/common/app"
	"finance/internal/modules/common/web"
)

// Register adds the deposit routes (signed-in users only).
func Register(router chi.Router, deps app.Deps) {
	handler := &handler{deps: deps, repository: NewRepository(deps.DB)}
	router.Get("/deposits", handler.showDeposits)
	router.Post("/deposits", handler.createDeposit)
	router.Get("/deposits/{id}", handler.showDeposit)
	router.Post("/deposits/{id}", handler.updateDeposit)
	router.Post("/deposits/{id}/ops", handler.addOperation)
	router.Post("/deposits/{id}/ops/{operationID}/delete", handler.deleteOperation)
	router.Post("/deposits/{id}/close", handler.closeEarly)
	router.Post("/deposits/{id}/delete", handler.deleteDeposit)
}

type handler struct {
	deps       app.Deps
	repository *Repository
}

func depositPath(id int64) string { return "/deposits/" + strconv.FormatInt(id, 10) }

// showDeposits: GET /deposits — totals and active deposits.
func (h *handler) showDeposits(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	viewer, scope := access.ViewerFrom(ctx), access.ScopeFrom(ctx)
	deposits, err := h.repository.List(ctx, viewer, scope)
	if err != nil {
		h.deps.ServerError(w, r, err)
		return
	}
	page := BuildDepositsPage(deposits, viewer, scope, h.deps.Today())
	page.NewDepositForm = DepositFormView{
		Form:      NewDepositForm(h.deps.Now(), viewer.InGroup() && scope == access.ScopeShared),
		GroupName: viewer.GroupName, Action: "/deposits",
	}
	h.deps.Render(w, r, http.StatusOK, DepositsPageView(page))
}

// createDeposit: POST /deposits.
func (h *handler) createDeposit(w http.ResponseWriter, r *http.Request) {
	viewer := access.ViewerFrom(r.Context())
	form := ReadDepositForm(r)
	input, fieldErrors := form.Validate()
	if fieldErrors.Empty() {
		id, err := h.repository.Create(r.Context(), viewer, input)
		switch {
		case errors.Is(err, access.ErrNoGroup):
			fieldErrors[web.FormError] = err.Error()
		case err != nil:
			h.deps.ServerError(w, r, err)
			return
		default:
			h.deps.Log.Info("deposit created", "user_id", viewer.UserID, "id", id)
			h.deps.Redirect(w, r, depositPath(id))
			return
		}
	}
	h.renderDepositFormErrors(w, r, DepositFormView{Form: form, Errors: fieldErrors, GroupName: viewer.GroupName, Action: "/deposits"})
}

// updateDeposit: POST /deposits/{id} — the edit form.
func (h *handler) updateDeposit(w http.ResponseWriter, r *http.Request) {
	deposit, found := h.depositFromURL(w, r)
	if !found {
		return
	}
	viewer := access.ViewerFrom(r.Context())
	form := ReadDepositForm(r)
	input, fieldErrors := form.Validate()
	if fieldErrors.Empty() {
		err := h.repository.Update(r.Context(), viewer, deposit.ID, input)
		switch {
		case errors.Is(err, access.ErrNoGroup):
			fieldErrors[web.FormError] = err.Error()
		case errors.Is(err, ErrNotFound):
			fieldErrors[web.FormError] = "Зробити спільний депозит особистим може лише той, хто його відкрив"
		case err != nil:
			h.deps.ServerError(w, r, err)
			return
		default:
			h.deps.Redirect(w, r, depositPath(deposit.ID))
			return
		}
	}
	h.renderDepositFormErrors(w, r, DepositFormView{Form: form, Errors: fieldErrors, GroupName: viewer.GroupName, Action: depositPath(deposit.ID)})
}

func (h *handler) renderDepositFormErrors(w http.ResponseWriter, r *http.Request, view DepositFormView) {
	if web.IsHTMX(r) {
		h.deps.Render(w, r, http.StatusUnprocessableEntity, DepositFormFields(view))
		return
	}
	h.deps.Render(w, r, http.StatusUnprocessableEntity, DepositFormPage(view))
}

// showDeposit: GET /deposits/{id}?show=… — the statement and actions.
func (h *handler) showDeposit(w http.ResponseWriter, r *http.Request) {
	deposit, found := h.depositFromURL(w, r)
	if !found {
		return
	}
	page := h.depositPage(r, deposit)
	page.Filter = ParseStatementFilter(r.URL.Query().Get("show"))
	h.deps.Render(w, r, http.StatusOK, DepositPageView(page))
}

// addOperation: POST /deposits/{id}/ops — a top-up or a withdrawal.
func (h *handler) addOperation(w http.ResponseWriter, r *http.Request) {
	deposit, found := h.depositFromURL(w, r)
	if !found {
		return
	}
	form := ReadOperationForm(r)
	amount, fieldErrors := form.Validate(deposit, h.deps.Today())
	if !fieldErrors.Empty() {
		page := h.depositPage(r, deposit)
		page.OperationForm, page.Errors = form, fieldErrors
		h.deps.Render(w, r, http.StatusUnprocessableEntity, DepositPageView(page))
		return
	}
	if err := h.repository.AddOperation(r.Context(), access.ViewerFrom(r.Context()), deposit.ID, form.Date, amount); err != nil {
		h.deps.ServerError(w, r, err)
		return
	}
	h.deps.Redirect(w, r, depositPath(deposit.ID))
}

// deleteOperation: POST /deposits/{id}/ops/{operationID}/delete. The opening
// operation can't be deleted — it changes with the deposit's edit form.
func (h *handler) deleteOperation(w http.ResponseWriter, r *http.Request) {
	deposit, found := h.depositFromURL(w, r)
	if !found {
		return
	}
	operationID, err := strconv.ParseInt(chi.URLParam(r, "operationID"), 10, 64)
	if err != nil || len(deposit.Operations) == 0 || deposit.Operations[0].ID == operationID {
		http.NotFound(w, r)
		return
	}
	err = h.repository.DeleteOperation(r.Context(), access.ViewerFrom(r.Context()), deposit.ID, operationID)
	if errors.Is(err, ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		h.deps.ServerError(w, r, err)
		return
	}
	backTo := depositPath(deposit.ID)
	if filter := ParseStatementFilter(r.PostFormValue("show")); filter != FilterAll {
		backTo += "?show=" + string(filter)
	}
	h.deps.Redirect(w, r, backTo)
}

// closeEarly: POST /deposits/{id}/close.
func (h *handler) closeEarly(w http.ResponseWriter, r *http.Request) {
	deposit, found := h.depositFromURL(w, r)
	if !found {
		return
	}
	form := ReadEarlyClosingForm(r)
	amount, fieldErrors := form.Validate(deposit)
	if !fieldErrors.Empty() {
		page := h.depositPage(r, deposit)
		page.EarlyClosingForm, page.Errors = form, fieldErrors
		h.deps.Render(w, r, http.StatusUnprocessableEntity, DepositPageView(page))
		return
	}
	if err := h.repository.CloseEarly(r.Context(), access.ViewerFrom(r.Context()), deposit.ID, form.Date, amount); err != nil {
		h.deps.ServerError(w, r, err)
		return
	}
	h.deps.Redirect(w, r, depositPath(deposit.ID))
}

// deleteDeposit: POST /deposits/{id}/delete — with all its operations.
func (h *handler) deleteDeposit(w http.ResponseWriter, r *http.Request) {
	deposit, found := h.depositFromURL(w, r)
	if !found {
		return
	}
	viewer := access.ViewerFrom(r.Context())
	if err := h.repository.Delete(r.Context(), viewer, deposit.ID); err != nil {
		h.deps.ServerError(w, r, err)
		return
	}
	h.deps.Log.Info("deposit deleted", "user_id", viewer.UserID, "id", deposit.ID)
	h.deps.Redirect(w, r, "/deposits")
}

// depositFromURL loads the {id} deposit, answering 404 if it isn't visible.
func (h *handler) depositFromURL(w http.ResponseWriter, r *http.Request) (Deposit, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return Deposit{}, false
	}
	deposit, err := h.repository.Get(r.Context(), access.ViewerFrom(r.Context()), id)
	if errors.Is(err, ErrNotFound) {
		http.NotFound(w, r)
		return deposit, false
	}
	if err != nil {
		h.deps.ServerError(w, r, err)
		return deposit, false
	}
	return deposit, true
}

// depositPage has the defaults: today's date in the forms, no errors.
func (h *handler) depositPage(r *http.Request, deposit Deposit) DepositPage {
	today := h.deps.Today()
	return DepositPage{
		Deposit: deposit, Calculation: CalculateDeposit(deposit, today), Today: today,
		OperationForm:    OperationForm{Kind: string(OperationTopUp), Date: today},
		EarlyClosingForm: EarlyClosingForm{Date: today},
		EditForm: DepositFormView{
			Form: DepositFormOf(deposit), GroupName: access.ViewerFrom(r.Context()).GroupName, Action: depositPath(deposit.ID),
		},
	}
}
