// Package auth is signing in and out. Users are created only by the
// `server create-user` command; the session and password machinery lives in
// core/security.
package auth

import (
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"finance/internal/core/security"
	"finance/internal/modules/common/app"
	"finance/internal/modules/common/web"
)

// Setup is what the login needs besides the common deps.
type Setup struct {
	Sessions       *security.Sessions
	Cookie         security.Cookie
	PasswordParams security.Params
}

// Register adds GET/POST /login (signed-out only) and POST /logout. The
// router must already run security.LoadUser.
func Register(router chi.Router, deps app.Deps, setup Setup) {
	handler := &handler{
		deps: deps, Setup: setup,
		// Per-IP is looser than per-username: behind the tunnel both users may
		// share one IP, and one person's typos must not lock the other out.
		ipLimiter:   security.NewLimiter(20, 15*time.Minute, 15*time.Minute),
		userLimiter: security.NewLimiter(5, 15*time.Minute, 15*time.Minute),
	}
	router.Post("/logout", handler.logout)
	router.Group(func(router chi.Router) {
		router.Use(security.RedirectIfAuthed(web.Join(deps.Config.BasePath, "/")))
		router.Get("/login", handler.showLogin)
		router.Post("/login", handler.login)
	})
}

type handler struct {
	deps app.Deps
	Setup
	ipLimiter, userLimiter *security.Limiter
}

func (h *handler) showLogin(w http.ResponseWriter, r *http.Request) {
	h.deps.Render(w, r, http.StatusOK, LoginPage(LoginForm{}))
}

// login: the same answer and timing for "no such user" and "wrong password".
func (h *handler) login(w http.ResponseWriter, r *http.Request) {
	username := security.NormalizeUsername(r.PostFormValue("username"))
	password := r.PostFormValue("password")
	ip := security.ClientIP(r)
	ipKey, userKey := "ip:"+ip, "user:"+username
	form := LoginForm{Username: username}

	if !h.ipLimiter.Allowed(ipKey) || !h.userLimiter.Allowed(userKey) {
		h.deps.Log.Warn("login rate limited", "username", username, "ip", ip)
		form.Error = "Забагато невдалих спроб. Спробуйте через 15 хвилин."
		h.deps.Render(w, r, http.StatusTooManyRequests, LoginPage(form))
		return
	}
	user, err := security.Authenticate(r.Context(), h.deps.DB, username, password, h.PasswordParams)
	if errors.Is(err, security.ErrBadCredentials) {
		h.ipLimiter.Fail(ipKey)
		h.userLimiter.Fail(userKey)
		h.deps.Log.Warn("login failed", "username", username, "ip", ip)
		form.Error = err.Error()
		h.deps.Render(w, r, http.StatusUnauthorized, LoginPage(form))
		return
	}
	if err != nil {
		h.deps.ServerError(w, r, err)
		return
	}
	h.userLimiter.Reset(userKey)
	token, err := h.Sessions.Create(r.Context(), user.ID, ip, r.UserAgent())
	if err != nil {
		h.deps.ServerError(w, r, err)
		return
	}
	h.Cookie.Set(w, token, h.Sessions.TTL)
	h.deps.Log.Info("login", "user_id", user.ID, "ip", ip)
	h.deps.Redirect(w, r, "/")
}

func (h *handler) logout(w http.ResponseWriter, r *http.Request) {
	if err := h.Sessions.Delete(r.Context(), h.Cookie.Token(r)); err != nil {
		h.deps.ServerError(w, r, err)
		return
	}
	h.Cookie.Clear(w)
	h.deps.Redirect(w, r, "/login")
}
