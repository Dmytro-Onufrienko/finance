// Package app holds what every module receives when it registers its routes.
package app

import (
	"database/sql"
	"log/slog"
	"net/http"
	"time"

	"github.com/a-h/templ"

	"finance/internal/core/config"
	"finance/internal/modules/common/dates"
	"finance/internal/modules/common/web"
)

// Deps are the shared dependencies of the modules.
type Deps struct {
	DB     *sql.DB
	Log    *slog.Logger
	Config *config.Config
}

// Now is the current time in the app's time zone (Europe/Kyiv).
func (d Deps) Now() time.Time { return time.Now().In(d.Config.Location) }

// Today is the current calendar date, "YYYY-MM-DD".
func (d Deps) Today() string { return d.Now().Format(dates.Layout) }

// CookiePath scopes our cookies to the app's base path.
func (d Deps) CookiePath() string {
	if d.Config.BasePath == "" {
		return "/"
	}
	return d.Config.BasePath
}

// Render writes a page or fragment with the given status.
func (d Deps) Render(w http.ResponseWriter, r *http.Request, status int, component templ.Component) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := component.Render(r.Context(), w); err != nil {
		d.Log.Error("render", "path", r.URL.Path, "err", err)
	}
}

// Redirect after a successful form submit: HX-Redirect for htmx, 303 otherwise.
// path is an app path ("/deposits/5"); the base path is added here.
func (d Deps) Redirect(w http.ResponseWriter, r *http.Request, path string) {
	target := web.URL(r.Context(), path)
	if web.IsHTMX(r) {
		w.Header().Set("HX-Redirect", target)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, target, http.StatusSeeOther) //nolint:gosec // callers pass app paths; query values are whitelisted
}

// ServerError logs the error and answers 500 without details.
func (d Deps) ServerError(w http.ResponseWriter, r *http.Request, err error) {
	d.Log.Error("handler", "path", r.URL.Path, "err", err)
	http.Error(w, "Внутрішня помилка сервера", http.StatusInternalServerError)
}
