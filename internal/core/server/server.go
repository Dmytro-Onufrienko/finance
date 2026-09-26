// Package server wires the router, middleware and static assets.
package server

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"finance/internal/core/config"
	"finance/internal/core/security"
	"finance/internal/modules/auth"
	"finance/internal/modules/bonds"
	"finance/internal/modules/common/access"
	"finance/internal/modules/common/app"
	"finance/internal/modules/common/ui/templui/utils"
	"finance/internal/modules/common/web"
	"finance/internal/modules/deposits"
	"finance/internal/modules/devui"
	"finance/internal/modules/funds"
	"finance/internal/modules/overview"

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
	deps := app.Deps{DB: d.DB, Log: d.Log, Config: d.Cfg}
	loginURL := web.Join(d.Cfg.BasePath, "/login")

	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(web.WithEnv(r.Context(), env)))
		})
	})
	r.Use(cop.Handler)

	r.Handle("/static/*", http.StripPrefix("/static", staticHandler(d.Static, d.Cfg.IsProd())))
	r.Get("/healthz", healthz(deps))

	r.Group(func(r chi.Router) {
		r.Use(security.LoadUser(d.Sessions, cookie))
		auth.Register(r, deps, auth.Setup{Sessions: d.Sessions, Cookie: cookie, PasswordParams: d.Params})
		if !d.Cfg.IsProd() {
			devui.Register(r, deps)
		}

		// Every page below needs a signed-in user and knows the chosen scope.
		r.Group(func(r chi.Router) {
			r.Use(security.RequireAuth(loginURL), access.ScopeMiddleware)
			access.Register(r, deps)
			overview.Register(r, deps)
			bonds.Register(r, deps)
			deposits.Register(r, deps)
			funds.Register(r, deps)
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

// healthz answers 200 when the database answers a trivial query.
func healthz(deps app.Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		var one int
		if err := deps.DB.QueryRowContext(ctx, "SELECT 1").Scan(&one); err != nil {
			deps.Log.Error("healthz", "err", err)
			http.Error(w, "db unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte("ok"))
	}
}
