package server

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"finance/internal/core/config"
	"finance/internal/core/database"
	"finance/internal/core/security"
)

// newTestServer boots the full handler on a fresh DB with the given base path
// and env overrides.
type testServer struct {
	*httptest.Server
	DB *sql.DB
}

func newTestServer(t *testing.T, base string, env map[string]string) testServer {
	t.Helper()
	vars := map[string]string{"APP_BASE_PATH": base, "APP_ENV": "production"}
	for k, v := range env {
		vars[k] = v
	}
	cfg, err := config.Load(func(k string) string { return vars[k] })
	if err != nil {
		t.Fatal(err)
	}
	d, err := database.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := database.Migrate(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	static := fstest.MapFS{
		"css/app.css":    {Data: []byte("body{}")},
		"css/app.css.gz": {Data: []byte("gz")},
		"js/app.js":      {Data: []byte("console.log(1)")},
	}
	// No self-registration: users are created directly (like `server create-user`).
	if _, err := security.CreateUser(context.Background(), d, "Alice", pw, testParams); err != nil {
		t.Fatal(err)
	}
	sessions := &security.Sessions{DB: d, TTL: cfg.SessionTTL, IdleTTL: cfg.SessionIdleTTL}
	h, err := New(Deps{
		Cfg: cfg, DB: d, Log: slog.New(slog.DiscardHandler), Static: static, Sessions: sessions,
		Params: testParams,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return testServer{srv, d}
}

var testParams = security.Params{Memory: 1024, Time: 1, Threads: 1}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func get(t *testing.T, c *http.Client, u string, hdr ...string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, u, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, string(b)
}

func TestBasePaths(t *testing.T) {
	for _, base := range []string{"", "/finance"} {
		t.Run("base="+base, func(t *testing.T) {
			srv := newTestServer(t, base, nil)
			c := &http.Client{CheckRedirect: noRedirect}

			if resp, body := get(t, c, srv.URL+base+"/healthz"); resp.StatusCode != 200 || body != "ok" {
				t.Fatalf("healthz: %d %q", resp.StatusCode, body)
			}
			resp, _ := get(t, c, srv.URL+base+"/static/js/app.js?v=1")
			if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Cache-Control"), "immutable") {
				t.Fatalf("static: %d %q", resp.StatusCode, resp.Header.Get("Cache-Control"))
			}
			if resp, _ := get(t, c, srv.URL+base+"/static/js/"); resp.StatusCode != 404 {
				t.Fatalf("dir listing must be 404, got %d", resp.StatusCode)
			}
			if base != "" {
				resp, _ := get(t, c, srv.URL+base)
				if resp.StatusCode != http.StatusMovedPermanently || resp.Header.Get("Location") != base+"/" {
					t.Fatalf("bare base: %d %q", resp.StatusCode, resp.Header.Get("Location"))
				}
				if resp, _ := get(t, c, srv.URL+"/healthz"); resp.StatusCode != 404 {
					t.Fatalf("outside base must 404, got %d", resp.StatusCode)
				}
			}
		})
	}
}

func TestStaticGzip(t *testing.T) {
	srv := newTestServer(t, "", nil)
	tr := &http.Transport{DisableCompression: true}
	c := &http.Client{Transport: tr}
	resp, body := get(t, c, srv.URL+"/static/css/app.css", "Accept-Encoding", "gzip, br")
	if resp.Header.Get("Content-Encoding") != "gzip" || body != "gz" || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/css") {
		t.Fatalf("got %q %q %q", resp.Header.Get("Content-Encoding"), resp.Header.Get("Content-Type"), body)
	}
}

func TestSecurityHeaders(t *testing.T) {
	srv := newTestServer(t, "/finance", nil)
	resp, _ := get(t, http.DefaultClient, srv.URL+"/finance/healthz")
	for _, h := range []string{
		"Content-Security-Policy", "X-Content-Type-Options", "Referrer-Policy",
		"Permissions-Policy", "Cross-Origin-Opener-Policy", "Strict-Transport-Security",
	} {
		if resp.Header.Get(h) == "" {
			t.Errorf("missing %s", h)
		}
	}
	if csp := resp.Header.Get("Content-Security-Policy"); strings.Contains(csp, "unsafe-inline") {
		t.Errorf("CSP allows unsafe-inline: %s", csp)
	}
}

func TestRealIP(t *testing.T) {
	var got string
	h := realIP(true)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r.RemoteAddr }))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-Forwarded-For", "6.6.6.6, 1.2.3.4")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if got != "1.2.3.4:0" {
		t.Fatalf("got %q", got)
	}
}
