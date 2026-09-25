// Package server wires the router, middleware and static assets.
package server

import (
	"database/sql"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"finance/internal/core/security"
	"finance/internal/core/config"
	"finance/internal/handlers"
	"finance/internal/modules/common/web"
	"finance/internal/modules/common/ui/templui/utils"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

type Deps struct {
	Cfg      *config.Config
	DB       *sql.DB
	Log      *slog.Logger
	Static   fs.FS // contents of static/ (css, js, fonts, htmx)
	Sessions *security.Sessions
	Params   security.Params // argon2id; zero value → security.DefaultParams
}

// New builds the full HTTP handler, mounted under cfg.BasePath.
func New(d Deps) (http.Handler, error) {
	hashes, err := assetHashes(d.Static)
	if err != nil {
		return nil, fmt.Errorf("hash static assets: %w", err)
	}
	env := &web.Env{Base: d.Cfg.BasePath, Dev: !d.Cfg.IsProd(), Assets: hashes}

	// CSRF: rejects cross-origin state-changing requests via Sec-Fetch-Site / Origin.
	cop := http.NewCrossOriginProtection()
	if d.Cfg.PublicURL != "" {
		u, _ := url.Parse(d.Cfg.PublicURL) // validated in config
		if err := cop.AddTrustedOrigin(u.Scheme + "://" + u.Host); err != nil {
			return nil, err
		}
	}

	// templUI component scripts build URLs through this global hook (no ctx);
	// the base path is fixed per process, so a global is fine.
	utils.ScriptURL = func(p string) string {
		u := web.Join(d.Cfg.BasePath, p)
		if h, ok := hashes[strings.TrimPrefix(p, "/static/")]; ok {
			u += "?v=" + h
		}
		return u
	}

	if d.Params == (security.Params{}) {
		d.Params = security.DefaultParams
	}
	cookie := security.Cookie{Name: "finance_session", Path: d.Cfg.BasePath, Secure: d.Cfg.IsProd()}
	if d.Cfg.IsProd() {
		cookie.Name = "__Secure-finance_session"
	}
	if cookie.Path == "" {
		cookie.Path = "/"
	}
	h := &handlers.Handlers{
		Cfg: d.Cfg, DB: d.DB, Log: d.Log, Sessions: d.Sessions, Cookie: cookie, Params: d.Params,
		IPLimiter:   security.NewLimiter(20, 15*time.Minute, 15*time.Minute),
		UserLimiter: security.NewLimiter(5, 15*time.Minute, 15*time.Minute),
	}
	loginURL, homeURL := web.Join(d.Cfg.BasePath, "/login"), web.Join(d.Cfg.BasePath, "/")

	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(web.WithEnv(r.Context(), env)))
		})
	})
	r.Use(cop.Handler)

	r.Handle("/static/*", http.StripPrefix("/static", staticHandler(d.Static, d.Cfg.IsProd())))
	r.Get("/healthz", h.Healthz)

	r.Group(func(r chi.Router) {
		r.Use(security.LoadUser(d.Sessions, cookie))
		r.Post("/logout", h.Logout)
		if !d.Cfg.IsProd() {
			r.Get("/dev/ui", h.DevUI)
		}

		r.Group(func(r chi.Router) {
			r.Use(security.RedirectIfAuthed(homeURL))
			r.Get("/login", h.LoginForm)
			r.Post("/login", h.Login)
		})

		r.Group(func(r chi.Router) {
			r.Use(security.RequireAuth(loginURL), h.WithScope)
			r.Get("/", h.Overview)
			r.Get("/bonds", h.Bonds)
			r.Post("/scope", h.SetScope)
			r.Post("/bonds", h.CreateLot)
			r.Get("/deposits", h.Deposits)
			r.Post("/deposits", h.CreateDeposit)
			r.Get("/deposits/{id}", h.Deposit)
			r.Post("/deposits/{id}", h.UpdateDeposit)
			r.Post("/deposits/{id}/ops/{op}/delete", h.DeleteDepositOp)
			r.Post("/deposits/{id}/ops", h.AddDepositOp)
			r.Post("/deposits/{id}/close", h.CloseDeposit)
			r.Post("/deposits/{id}/delete", h.DeleteDeposit)
		})
	})

	root := mountBase(d.Cfg.BasePath, r)
	for _, mw := range []func(http.Handler) http.Handler{
		limitBody,
		securityHeaders(d.Cfg.IsProd()),
		recoverPanics(d.Log),
		logRequests(d.Log),
		realIP(d.Cfg.TrustedProxy),
		middleware.RequestID,
	} {
		root = mw(root)
	}
	return root, nil
}
