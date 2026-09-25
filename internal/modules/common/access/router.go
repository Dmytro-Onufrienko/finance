package access

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5"

	"finance/internal/modules/common/app"
	"finance/internal/modules/common/web"
)

const scopeCookieName = "finance_scope"

// Register adds the scope switch endpoint (POST /scope).
func Register(router chi.Router, deps app.Deps) {
	router.Post("/scope", switchScope(deps))
}

// ScopeMiddleware reads the chosen scope from the cookie. Shared needs a
// group; for a group member it is the default.
func ScopeMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scope := ScopePersonal
		if ViewerFrom(r.Context()).InGroup() {
			scope = ScopeShared
			if cookie, err := r.Cookie(scopeCookieName); err == nil && Scope(cookie.Value) == ScopePersonal {
				scope = ScopePersonal
			}
		}
		next.ServeHTTP(w, r.WithContext(withScope(r.Context(), scope)))
	})
}

// switchScope stores the chosen scope and returns to the page it was switched on.
func switchScope(deps app.Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope := Scope(r.PostFormValue("scope"))
		if scope != ScopePersonal && scope != ScopeShared {
			http.Error(w, "bad scope", http.StatusBadRequest)
			return
		}
		http.SetCookie(w, &http.Cookie{ //nolint:gosec // Secure is false only in dev (plain HTTP)
			Name: scopeCookieName, Value: string(scope), Path: deps.CookiePath(), MaxAge: 365 * 24 * 3600,
			HttpOnly: true, Secure: deps.Config.IsProd(), SameSite: http.SameSiteLaxMode,
		})
		http.Redirect(w, r, previousPage(r), http.StatusSeeOther) //nolint:gosec // previousPage returns only a path under our base (tested)
	}
}

// previousPage is the Referer's path if it is one of our pages, else home.
// Only the path is used, so it can never redirect to another host.
func previousPage(r *http.Request) string {
	home := web.URL(r.Context(), "/")
	referer, err := url.Parse(r.Referer())
	if err != nil || referer.Host != r.Host || !strings.HasPrefix(referer.Path, strings.TrimSuffix(home, "/")+"/") {
		return home
	}
	return referer.Path
}
