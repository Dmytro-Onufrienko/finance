// Package web holds request-scoped helpers shared by Go handlers and templ
// components: base-path aware URLs, cache-busted asset URLs, dev flag.
package web

import (
	"context"
	"net/http"
	"strings"
)

// Env is per-app view configuration, injected into each request context.
type Env struct {
	Base   string            // "" or "/finance"
	Dev    bool              // APP_ENV=development
	Assets map[string]string // static path → content hash, e.g. "css/app.css" → "3fa1…"
}

type ctxKey struct{}

func WithEnv(ctx context.Context, e *Env) context.Context {
	return context.WithValue(ctx, ctxKey{}, e)
}

func EnvFrom(ctx context.Context) *Env {
	if e, ok := ctx.Value(ctxKey{}).(*Env); ok {
		return e
	}
	return &Env{}
}

// Join prefixes an app-absolute path with the base path: ("/finance", "/login") → "/finance/login".
func Join(base, p string) string {
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return base + p
}

// URL is the single way to build links, hx-* targets, form actions and redirects.
func URL(ctx context.Context, p string) string { return Join(EnvFrom(ctx).Base, p) }

// Asset returns the URL of a static file with a content-hash query for cache busting.
func Asset(ctx context.Context, p string) string {
	e := EnvFrom(ctx)
	p = strings.TrimPrefix(p, "/")
	u := Join(e.Base, "/static/"+p)
	if h, ok := e.Assets[p]; ok {
		u += "?v=" + h
	}
	return u
}

// IsHTMX reports whether the request was made by htmx (fragment expected).
func IsHTMX(r *http.Request) bool { return r.Header.Get("HX-Request") == "true" }
