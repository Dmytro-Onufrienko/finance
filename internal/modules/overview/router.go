package overview

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"finance/internal/modules/bonds"
	"finance/internal/modules/common/access"
	"finance/internal/modules/common/app"
	"finance/internal/modules/deposits"
)

// Register adds the dashboard (GET /).
func Register(router chi.Router, deps app.Deps) {
	bondRepository, depositRepository := bonds.NewRepository(deps.DB), deposits.NewRepository(deps.DB)
	router.Get("/", func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		viewer, scope := access.ViewerFrom(ctx), access.ScopeFrom(ctx)
		purchases, err := bondRepository.ListPurchases(ctx, viewer, scope)
		if err != nil {
			deps.ServerError(w, r, err)
			return
		}
		depositList, err := depositRepository.List(ctx, viewer, scope)
		if err != nil {
			deps.ServerError(w, r, err)
			return
		}
		deps.Render(w, r, http.StatusOK, OverviewPageView(BuildOverviewPage(purchases, depositList, viewer, scope, deps.Now())))
	})
}
