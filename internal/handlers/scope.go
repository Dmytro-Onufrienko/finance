package handlers

import (
	"net/http"
	"net/url"
	"strings"

	"finance/internal/auth"
	"finance/internal/views"
)

const scopeCookie = "finance_scope"

// WithScope resolves the portfolio view (personal | shared) from the cookie.
// Shared needs a group; the default is shared when the user has one.
func (h *Handlers) WithScope(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := auth.UserFrom(r.Context())
		scope := views.ScopePersonal
		if u != nil && u.GroupID != 0 {
			scope = views.ScopeShared
			if c, err := r.Cookie(scopeCookie); err == nil && c.Value == views.ScopePersonal {
				scope = views.ScopePersonal
			}
		}
		next.ServeHTTP(w, r.WithContext(views.WithScope(r.Context(), scope)))
	})
}

// SetScope stores the chosen view and goes back to the page it was switched on.
func (h *Handlers) SetScope(w http.ResponseWriter, r *http.Request) {
	scope := r.PostFormValue("scope")
	if scope != views.ScopePersonal && scope != views.ScopeShared {
		http.Error(w, "bad scope", http.StatusBadRequest)
		return
	}
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // Secure is false only in dev (plain HTTP)
		Name: scopeCookie, Value: scope, Path: h.Cookie.Path, MaxAge: 365 * 24 * 3600,
		HttpOnly: true, Secure: h.Cookie.Secure, SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, backTo(r), http.StatusSeeOther) //nolint:gosec // backTo returns only a path under our base (tested)
}

// backTo returns the Referer's path if it is one of our pages, else home.
// Only the path is used, so it can never redirect to another host.
func backTo(r *http.Request) string {
	home := views.URL(r.Context(), "/")
	u, err := url.Parse(r.Referer())
	if err != nil || u.Host != r.Host || !strings.HasPrefix(u.Path, strings.TrimSuffix(home, "/")+"/") {
		return home
	}
	return u.Path
}
