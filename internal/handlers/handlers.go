// Package handlers contains HTTP handlers grouped by feature.
package handlers

import (
	"database/sql"
	"log/slog"
	"net/http"

	"finance/internal/core/security"
	"finance/internal/core/config"

	"github.com/a-h/templ"
)

type Handlers struct {
	Cfg      *config.Config
	DB       *sql.DB
	Log      *slog.Logger
	Sessions *security.Sessions
	// Login rate limits. Per-IP is looser than per-username: behind the tunnel
	// (or without X-Forwarded-For) both users may share one IP, and one
	// person's typos must not lock the other out.
	IPLimiter   *security.Limiter
	UserLimiter *security.Limiter
	Cookie      security.Cookie
	Params      security.Params
}

// render writes a templ component as HTML with the given status.
func (h *Handlers) render(w http.ResponseWriter, r *http.Request, status int, c templ.Component) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := c.Render(r.Context(), w); err != nil {
		h.Log.Error("render", "path", r.URL.Path, "err", err)
	}
}

func (h *Handlers) serverError(w http.ResponseWriter, r *http.Request, err error) {
	h.Log.Error("handler", "path", r.URL.Path, "err", err)
	http.Error(w, "Внутрішня помилка сервера", http.StatusInternalServerError)
}

// startSession creates a fresh session and sets the cookie.
func (h *Handlers) startSession(w http.ResponseWriter, r *http.Request, userID int64) error {
	token, err := h.Sessions.Create(r.Context(), userID, security.ClientIP(r), r.UserAgent())
	if err != nil {
		return err
	}
	h.Cookie.Set(w, token, h.Sessions.TTL)
	return nil
}
