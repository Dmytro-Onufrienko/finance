package security

import (
	"context"
	"net/http"
	"time"
)

type ctxKey struct{}

func UserFrom(ctx context.Context) *User {
	u, _ := ctx.Value(ctxKey{}).(*User)
	return u
}

func WithUser(ctx context.Context, u *User) context.Context {
	return context.WithValue(ctx, ctxKey{}, u)
}

// Cookie describes the session cookie. Name is "__Secure-finance_session" in
// production (HTTPS via tunnel), "finance_session" in dev (plain HTTP).
type Cookie struct {
	Name   string
	Path   string // base path, e.g. "/finance" ("/" when empty)
	Secure bool
}

func (c Cookie) Set(w http.ResponseWriter, token string, ttl time.Duration) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // Secure is false only in dev (plain HTTP)
		Name: c.Name, Value: token, Path: c.Path, MaxAge: int(ttl.Seconds()),
		HttpOnly: true, Secure: c.Secure, SameSite: http.SameSiteStrictMode,
	})
}

func (c Cookie) Clear(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // Secure is false only in dev (plain HTTP)
		Name: c.Name, Value: "", Path: c.Path, MaxAge: -1,
		HttpOnly: true, Secure: c.Secure, SameSite: http.SameSiteStrictMode,
	})
}

func (c Cookie) Token(r *http.Request) string {
	if ck, err := r.Cookie(c.Name); err == nil {
		return ck.Value
	}
	return ""
}

// LoadUser puts the session user (if any) into the request context.
func LoadUser(s *Sessions, c Cookie) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if tok := c.Token(r); tok != "" {
				if u, err := s.Lookup(r.Context(), tok); err == nil {
					r = r.WithContext(WithUser(r.Context(), u))
				} else {
					c.Clear(w)
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RequireAuth redirects anonymous users to loginURL (HX-Redirect for htmx).
func RequireAuth(loginURL string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if UserFrom(r.Context()) == nil {
				redirect(w, r, loginURL)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RedirectIfAuthed sends logged-in users away from the login page.
func RedirectIfAuthed(homeURL string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if UserFrom(r.Context()) != nil {
				redirect(w, r, homeURL)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func redirect(w http.ResponseWriter, r *http.Request, url string) {
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", url)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, url, http.StatusSeeOther)
}
