package bonds

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"finance/internal/modules/common/access"
	"finance/internal/modules/common/app"
	"finance/internal/modules/common/web"
)

// Register adds the ОВДП routes (signed-in users only).
func Register(router chi.Router, deps app.Deps) {
	handler := &handler{deps: deps, repository: NewRepository(deps.DB)}
	router.Get("/bonds", handler.showPortfolio)
	router.Post("/bonds", handler.createPurchase)
}

type handler struct {
	deps       app.Deps
	repository *Repository
}

// showPortfolio: GET /bonds — totals, payout chart, active purchases.
func (h *handler) showPortfolio(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	viewer, scope := access.ViewerFrom(ctx), access.ScopeFrom(ctx)
	purchases, err := h.repository.ListPurchases(ctx, viewer, scope)
	if err != nil {
		h.deps.ServerError(w, r, err)
		return
	}
	page := BuildPortfolioPage(purchases, viewer, scope, h.deps.Now())
	form := NewPurchaseForm(h.deps.Today(), viewer.InGroup() && scope == access.ScopeShared)
	if page.PurchaseForm, err = h.purchaseFormView(r, form, nil); err != nil {
		h.deps.ServerError(w, r, err)
		return
	}
	h.deps.Render(w, r, http.StatusOK, PortfolioPageView(page))
}

// createPurchase: POST /bonds — from the modal (htmx) or the no-JS page.
func (h *handler) createPurchase(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	viewer := access.ViewerFrom(ctx)
	form := ReadPurchaseForm(r)
	input, fieldErrors := form.Validate(ctx, h.repository.FindBondByISIN, h.deps.Today())
	if fieldErrors.Empty() {
		_, err := h.repository.CreatePurchase(ctx, viewer, input)
		switch {
		case errors.Is(err, access.ErrNoGroup):
			fieldErrors[web.FormError] = err.Error()
		case err != nil:
			h.deps.ServerError(w, r, err)
			return
		default:
			h.deps.Log.Info("purchase created", "user_id", viewer.UserID, "isin", input.ISIN, "shared", input.Shared)
			h.deps.Redirect(w, r, "/bonds")
			return
		}
	}

	view, err := h.purchaseFormView(r, form, fieldErrors)
	if err != nil {
		h.deps.ServerError(w, r, err)
		return
	}
	if web.IsHTMX(r) {
		h.deps.Render(w, r, http.StatusUnprocessableEntity, PurchaseFormFields(view))
		return
	}
	h.deps.Render(w, r, http.StatusUnprocessableEntity, PurchaseFormPage(view))
}

func (h *handler) purchaseFormView(r *http.Request, form PurchaseForm, fieldErrors web.FieldErrors) (PurchaseFormView, error) {
	today := h.deps.Today()
	bondsOnSale, err := h.repository.ListBondsOnSale(r.Context(), today)
	return PurchaseFormView{
		Form: form, Errors: fieldErrors, BondsOnSale: bondsOnSale,
		GroupName: access.ViewerFrom(r.Context()).GroupName, Today: today,
	}, err
}
