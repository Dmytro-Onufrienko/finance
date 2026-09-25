package bonds

import (
	"errors"
	"net/http"
	"slices"
	"strconv"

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
	router.Get("/bonds/{id}", handler.showEditForm)
	router.Post("/bonds/{id}", handler.updatePurchase)
	router.Post("/bonds/{id}/delete", handler.deletePurchase)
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
	if page.PurchaseForm, err = h.purchaseFormView(r, PurchaseFormView{Form: form}); err != nil {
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

	h.renderFormErrors(w, r, PurchaseFormView{Form: form, Errors: fieldErrors})
}

// showEditForm: GET /bonds/{id} — the purchase form filled with saved values.
func (h *handler) showEditForm(w http.ResponseWriter, r *http.Request) {
	purchase, found := h.purchaseFromURL(w, r)
	if !found {
		return
	}
	view, err := h.purchaseFormView(r, PurchaseFormView{PurchaseID: purchase.ID, Form: PurchaseFormOf(purchase)})
	if err != nil {
		h.deps.ServerError(w, r, err)
		return
	}
	h.deps.Render(w, r, http.StatusOK, PurchaseFormPage(view))
}

// updatePurchase: POST /bonds/{id}. A sale stays as it was: the form doesn't edit it.
func (h *handler) updatePurchase(w http.ResponseWriter, r *http.Request) {
	purchase, found := h.purchaseFromURL(w, r)
	if !found {
		return
	}
	ctx := r.Context()
	viewer := access.ViewerFrom(ctx)
	form := ReadPurchaseForm(r)
	input, fieldErrors := form.Validate(ctx, h.repository.FindBondByISIN, h.deps.Today())
	if fieldErrors.Empty() {
		input.SoldAt, input.SaleAmount = purchase.SoldAt, purchase.SaleAmount
		err := h.repository.UpdatePurchase(ctx, viewer, purchase.ID, input)
		switch {
		case errors.Is(err, access.ErrNoGroup):
			fieldErrors[web.FormError] = err.Error()
		case errors.Is(err, ErrNotFound):
			fieldErrors[web.FormError] = "Зробити спільну покупку особистою може лише той, хто її купив"
		case err != nil:
			h.deps.ServerError(w, r, err)
			return
		default:
			h.deps.Log.Info("purchase updated", "user_id", viewer.UserID, "purchase_id", purchase.ID)
			h.deps.Redirect(w, r, "/bonds")
			return
		}
	}
	h.renderFormErrors(w, r, PurchaseFormView{PurchaseID: purchase.ID, Form: form, Errors: fieldErrors})
}

// deletePurchase: POST /bonds/{id}/delete.
func (h *handler) deletePurchase(w http.ResponseWriter, r *http.Request) {
	purchase, found := h.purchaseFromURL(w, r)
	if !found {
		return
	}
	viewer := access.ViewerFrom(r.Context())
	if err := h.repository.DeletePurchase(r.Context(), viewer, purchase.ID); err != nil {
		h.deps.ServerError(w, r, err)
		return
	}
	h.deps.Log.Info("purchase deleted", "user_id", viewer.UserID, "purchase_id", purchase.ID)
	h.deps.Redirect(w, r, "/bonds")
}

// renderFormErrors returns the form with messages: in place for htmx, as a page otherwise.
func (h *handler) renderFormErrors(w http.ResponseWriter, r *http.Request, view PurchaseFormView) {
	view, err := h.purchaseFormView(r, view)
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

// purchaseFormView adds the bond list and the viewer's group. An edited
// purchase keeps its bond in the list even when it is no longer on sale.
func (h *handler) purchaseFormView(r *http.Request, view PurchaseFormView) (PurchaseFormView, error) {
	ctx := r.Context()
	view.Today = h.deps.Today()
	view.GroupName = access.ViewerFrom(ctx).GroupName
	bondsOnSale, err := h.repository.ListBondsOnSale(ctx, view.Today)
	if err != nil {
		return view, err
	}
	onSale := slices.ContainsFunc(bondsOnSale, func(bond Bond) bool { return bond.ISIN == view.Form.ISIN })
	if !onSale && view.Form.ISIN != "" {
		if bond, err := h.repository.FindBondByISIN(ctx, view.Form.ISIN); err == nil {
			bondsOnSale = append([]Bond{bond}, bondsOnSale...)
		}
	}
	view.BondsOnSale = bondsOnSale
	return view, nil
}

func (h *handler) purchaseFromURL(w http.ResponseWriter, r *http.Request) (Purchase, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return Purchase{}, false
	}
	purchase, err := h.repository.GetPurchase(r.Context(), access.ViewerFrom(r.Context()), id)
	if errors.Is(err, ErrNotFound) {
		http.NotFound(w, r)
		return purchase, false
	}
	if err != nil {
		h.deps.ServerError(w, r, err)
		return purchase, false
	}
	return purchase, true
}
