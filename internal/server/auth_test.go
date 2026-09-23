package server

import (
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
)

func browser(t *testing.T) *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar, CheckRedirect: noRedirect}
}

// post sends a same-origin form POST (as a browser would: Sec-Fetch-Site).
func post(t *testing.T, c *http.Client, u string, form url.Values, hdr ...string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, u, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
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

func expectRedirect(t *testing.T, resp *http.Response, to string) {
	t.Helper()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != to {
		t.Fatalf("want 303 → %s, got %d → %q", to, resp.StatusCode, resp.Header.Get("Location"))
	}
}

const pw = "correct horse battery"

func TestAuthFlow(t *testing.T) {
	for _, base := range []string{"", "/finance"} {
		t.Run("base="+base, func(t *testing.T) {
			srv := newTestServer(t, base, map[string]string{"APP_ENV": "development"})
			c := browser(t)
			u := srv.URL + base

			// anonymous → login
			resp, _ := get(t, c, u+"/")
			expectRedirect(t, resp, base+"/login")
			// htmx request → HX-Redirect
			resp, _ = get(t, c, u+"/", "HX-Request", "true")
			if resp.Header.Get("HX-Redirect") != base+"/login" {
				t.Fatalf("HX-Redirect = %q", resp.Header.Get("HX-Redirect"))
			}

			// register: validation errors
			resp, body := post(t, c, u+"/register", url.Values{"username": {" "}, "password": {""}, "confirm": {""}})
			if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, "введіть") {
				t.Fatalf("register validation: %d", resp.StatusCode)
			}
			resp, _ = post(t, c, u+"/register", url.Values{"username": {"alice"}, "password": {pw}, "confirm": {pw + "x"}})
			if resp.StatusCode != http.StatusUnprocessableEntity {
				t.Fatalf("mismatched confirm: %d", resp.StatusCode)
			}
			// register ok → logged in
			resp, _ = post(t, c, u+"/register", url.Values{"username": {"Alice"}, "password": {pw}, "confirm": {pw}})
			expectRedirect(t, resp, base+"/")
			resp, body = get(t, c, u+"/")
			if resp.StatusCode != 200 || !strings.Contains(body, "alice") || !strings.Contains(body, "Дашборд") {
				t.Fatalf("dashboard: %d", resp.StatusCode)
			}
			// all links respect the base path
			if !strings.Contains(body, `action="`+base+`/logout"`) || !strings.Contains(body, `href="`+base+`/static/css/app.css?v=`) {
				t.Fatal("links missing base path")
			}
			// authed user is sent away from login
			resp, _ = get(t, c, u+"/login")
			expectRedirect(t, resp, base+"/")

			// logout → session gone
			resp, _ = post(t, c, u+"/logout", nil)
			expectRedirect(t, resp, base+"/login")
			resp, _ = get(t, c, u+"/")
			expectRedirect(t, resp, base+"/login")

			// wrong password
			resp, body = post(t, c, u+"/login", url.Values{"username": {"alice"}, "password": {"wrong password!!"}})
			if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(body, "неправильне") {
				t.Fatalf("wrong password: %d", resp.StatusCode)
			}
			// unknown user: same message
			_, body2 := post(t, c, u+"/login", url.Values{"username": {"nobody"}, "password": {"wrong password!!"}})
			if !strings.Contains(body2, "неправильне") {
				t.Fatal("unknown user message differs")
			}
			// login ok (case-insensitive)
			resp, _ = post(t, c, u+"/login", url.Values{"username": {"ALICE"}, "password": {pw}})
			expectRedirect(t, resp, base+"/")
			if resp, _ := get(t, c, u+"/"); resp.StatusCode != 200 {
				t.Fatalf("after login: %d", resp.StatusCode)
			}
		})
	}
}

func TestLoginRateLimit(t *testing.T) {
	srv := newTestServer(t, "", map[string]string{"APP_ENV": "development"})
	c := browser(t)
	for range 5 {
		post(t, c, srv.URL+"/login", url.Values{"username": {"bob"}, "password": {"wrong password!!"}})
	}
	resp, body := post(t, c, srv.URL+"/login", url.Values{"username": {"bob"}, "password": {"wrong password!!"}})
	if resp.StatusCode != http.StatusTooManyRequests || !strings.Contains(body, "Забагато") {
		t.Fatalf("expected 429, got %d", resp.StatusCode)
	}
}

// Both users share one IP (tunnel without X-Forwarded-For): one person's typos
// block their username, not the other user.
func TestRateLimitSharedIP(t *testing.T) {
	srv := newTestServer(t, "", map[string]string{"APP_ENV": "development"})
	c := browser(t)
	post(t, c, srv.URL+"/register", url.Values{"username": {"alice"}, "password": {pw}, "confirm": {pw}})
	post(t, c, srv.URL+"/logout", nil)
	for range 6 {
		post(t, c, srv.URL+"/login", url.Values{"username": {"bob"}, "password": {"wrong password!!"}})
	}
	resp, _ := post(t, c, srv.URL+"/login", url.Values{"username": {"alice"}, "password": {pw}})
	expectRedirect(t, resp, "/")
}

func TestRegistrationDisabled(t *testing.T) {
	srv := newTestServer(t, "/finance", map[string]string{"ALLOW_REGISTRATION": "false"})
	c := browser(t)
	if resp, _ := get(t, c, srv.URL+"/finance/register"); resp.StatusCode != 404 {
		t.Fatalf("GET register: %d", resp.StatusCode)
	}
	if resp, _ := post(t, c, srv.URL+"/finance/register", url.Values{"username": {"x"}}); resp.StatusCode != 404 {
		t.Fatalf("POST register: %d", resp.StatusCode)
	}
	if _, body := get(t, c, srv.URL+"/finance/login"); strings.Contains(body, "/register") {
		t.Fatal("login page links to register while disabled")
	}
}

func TestCSRFCrossOriginRejected(t *testing.T) {
	srv := newTestServer(t, "", map[string]string{"APP_ENV": "development"})
	c := browser(t)
	resp, _ := post(t, c, srv.URL+"/login", url.Values{"username": {"a"}, "password": {"b"}}, "Sec-Fetch-Site", "cross-site")
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("Sec-Fetch-Site cross-site: %d", resp.StatusCode)
	}
	// older browser without Sec-Fetch-Site: Origin mismatch
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/logout", nil)
	req.Header.Set("Origin", "https://evil.example")
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("foreign Origin: %d", resp.StatusCode)
	}
}

func TestProdCookieAttributes(t *testing.T) {
	srv := newTestServer(t, "/finance", nil) // production
	c := browser(t)
	post(t, c, srv.URL+"/finance/register", url.Values{"username": {"alice"}, "password": {pw}, "confirm": {pw}})
	resp, _ := post(t, &http.Client{CheckRedirect: noRedirect}, srv.URL+"/finance/login", url.Values{"username": {"alice"}, "password": {pw}})
	sc := resp.Header.Get("Set-Cookie")
	for _, want := range []string{"__Secure-finance_session=", "Path=/finance", "HttpOnly", "Secure", "SameSite=Strict"} {
		if !strings.Contains(sc, want) {
			t.Errorf("Set-Cookie %q missing %q", sc, want)
		}
	}
	if strings.Contains(sc, "Domain=") {
		t.Error("cookie must not set Domain")
	}
}
