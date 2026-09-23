// Package handlers contains HTTP handlers grouped by feature.
package handlers

import (
	"database/sql"
	"log/slog"
	"net/http"

	"finance/internal/config"

	"github.com/a-h/templ"
)

type Handlers struct {
	Cfg *config.Config
	DB  *sql.DB
	Log *slog.Logger
}

// render writes a templ component as HTML with the given status.
func (h *Handlers) render(w http.ResponseWriter, r *http.Request, status int, c templ.Component) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := c.Render(r.Context(), w); err != nil {
		h.Log.Error("render", "path", r.URL.Path, "err", err)
	}
}

// usernameFrom is a placeholder until auth lands (stage 4).
func usernameFrom(*http.Request) string { return "гість" }
