package handlers

import (
	"errors"
	"net/http"

	"finance/internal/auth"
	"finance/internal/views"
	"finance/internal/views/pages"
)

func (h *Handlers) LoginForm(w http.ResponseWriter, r *http.Request) {
	h.render(w, r, http.StatusOK, pages.Login(pages.LoginData{AllowRegistration: h.Cfg.AllowRegistration}))
}

func (h *Handlers) Login(w http.ResponseWriter, r *http.Request) {
	username := auth.NormalizeUsername(r.PostFormValue("username"))
	password := r.PostFormValue("password")
	ip := auth.ClientIP(r)
	ipKey, userKey := "ip:"+ip, "user:"+username
	data := pages.LoginData{Username: username, AllowRegistration: h.Cfg.AllowRegistration}

	if !h.IPLimiter.Allowed(ipKey) || !h.UserLimiter.Allowed(userKey) {
		h.Log.Warn("login rate limited", "username", username, "ip", ip)
		data.Error = "Забагато невдалих спроб. Спробуйте через 15 хвилин."
		h.render(w, r, http.StatusTooManyRequests, pages.Login(data))
		return
	}
	u, err := auth.Authenticate(r.Context(), h.DB, username, password, h.Params)
	if errors.Is(err, auth.ErrBadCredentials) {
		h.IPLimiter.Fail(ipKey)
		h.UserLimiter.Fail(userKey)
		h.Log.Warn("login failed", "username", username, "ip", ip)
		data.Error = err.Error()
		h.render(w, r, http.StatusUnauthorized, pages.Login(data))
		return
	}
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	h.UserLimiter.Reset(userKey)
	if err := h.startSession(w, r, u.ID); err != nil {
		h.serverError(w, r, err)
		return
	}
	h.Log.Info("login", "user_id", u.ID, "ip", ip)
	http.Redirect(w, r, views.URL(r.Context(), "/"), http.StatusSeeOther)
}

func (h *Handlers) Logout(w http.ResponseWriter, r *http.Request) {
	if err := h.Sessions.Delete(r.Context(), h.Cookie.Token(r)); err != nil {
		h.serverError(w, r, err)
		return
	}
	h.Cookie.Clear(w)
	http.Redirect(w, r, views.URL(r.Context(), "/login"), http.StatusSeeOther)
}
