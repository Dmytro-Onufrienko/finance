package server

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"finance/internal/auth"
)

func TestDepositsFlow(t *testing.T) {
	srv := newTestServer(t, "", map[string]string{"APP_ENV": "development"})
	c := login(t, srv)

	// validation: htmx gets the form back
	resp, body := post(t, c, srv.URL+"/deposits", url.Values{"rate": {"abc"}, "open_date": {"2026-05-12"}, "end_date": {"2026-01-01"}, "mode": {"payout"}, "tax": {"18"}, "levy": {"5"}}, "HX-Request", "true")
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("invalid: %d", resp.StatusCode)
	}
	for _, want := range []string{"Оберіть банк", "Ставка у відсотках", "Вкажіть суму", "пізніше дати відкриття"} {
		if !strings.Contains(body, want) {
			t.Errorf("error %q missing", want)
		}
	}

	// the monobank deposit from the statement
	form := url.Values{
		"bank": {"monobank"}, "rate": {"16"}, "amount": {"1000"}, "open_date": {"2026-05-12"}, "end_date": {"2028-05-12"},
		"mode": {"payout"}, "tax": {"18"}, "levy": {"5"}, "auto": {"1"}, "auto_amount": {"1000"}, "auto_day": {"1"},
	}
	resp, _ = post(t, c, srv.URL+"/deposits", form, "HX-Request", "true")
	loc := resp.Header.Get("HX-Redirect")
	if resp.StatusCode != http.StatusNoContent || !strings.HasPrefix(loc, "/deposits/") {
		t.Fatalf("create: %d %q", resp.StatusCode, loc)
	}
	var auto int64
	srv.DB.QueryRow(`SELECT auto_amount FROM deposits`).Scan(&auto)
	if auto != 100000 {
		t.Fatalf("auto amount %d", auto)
	}

	// statement page
	resp, body = get(t, c, srv.URL+loc)
	for _, want := range []string{"monobank · 16,00%", "Нарахування процентів", "Утримання військового збору", "Автопоповнення", "Повернення депозиту"} {
		if !strings.Contains(body, want) {
			t.Errorf("deposit page missing %q", want)
		}
	}
	if resp.StatusCode != 200 {
		t.Fatalf("deposit page %d", resp.StatusCode)
	}

	// top-up, then a withdrawal outside the term is rejected
	resp, _ = post(t, c, srv.URL+loc+"/ops", url.Values{"kind": {"topup"}, "date": {"2026-05-25"}, "amount": {"56"}})
	expectRedirect(t, resp, loc)
	resp, body = post(t, c, srv.URL+loc+"/ops", url.Values{"kind": {"withdraw"}, "date": {"2030-01-01"}, "amount": {"10"}})
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, "в межах строку") {
		t.Fatalf("bad op: %d", resp.StatusCode)
	}
	var ops int
	srv.DB.QueryRow(`SELECT count(*) FROM deposit_operations`).Scan(&ops)
	if ops != 2 {
		t.Fatalf("operations %d", ops)
	}

	// the deposits tab lists it; the overview counts it
	if _, body = get(t, c, srv.URL+"/deposits"); !strings.Contains(body, "Депозит 16,00%") {
		t.Error("deposits tab misses the deposit")
	}
	if _, body = get(t, c, srv.URL+"/"); !strings.Contains(body, "Податки сплачено") || !strings.Contains(body, "1 активних") {
		t.Error("overview misses deposits")
	}

	// another user can't see a personal deposit
	if _, err := auth.CreateUser(context.Background(), srv.DB, "bob", pw, testParams); err != nil {
		t.Fatal(err)
	}
	bob := browser(t)
	resp, _ = post(t, bob, srv.URL+"/login", url.Values{"username": {"bob"}, "password": {pw}})
	expectRedirect(t, resp, "/")
	if resp, _ := get(t, bob, srv.URL+loc); resp.StatusCode != 404 {
		t.Fatalf("bob sees alice's personal deposit: %d", resp.StatusCode)
	}
	if resp, _ := post(t, bob, srv.URL+loc+"/delete", nil); resp.StatusCode != 404 {
		t.Fatalf("bob deleted alice's deposit: %d", resp.StatusCode)
	}

	// close early, then delete
	resp, _ = post(t, c, srv.URL+loc+"/close", url.Values{"date": {"2026-08-01"}, "amount": {"2050"}})
	expectRedirect(t, resp, loc)
	if _, body = get(t, c, srv.URL+loc); !strings.Contains(body, "закритий достроково") {
		t.Error("not closed")
	}
	resp, _ = post(t, c, srv.URL+loc+"/delete", nil)
	expectRedirect(t, resp, "/deposits")
	srv.DB.QueryRow(`SELECT count(*) FROM deposit_operations`).Scan(&ops)
	if ops != 0 {
		t.Fatal("operations left after delete")
	}
}

func TestScopeSwitchReturnsToPage(t *testing.T) {
	srv := newTestServer(t, "/finance", map[string]string{"APP_ENV": "development"})
	c := browser(t)
	resp, _ := post(t, c, srv.URL+"/finance/login", url.Values{"username": {"alice"}, "password": {pw}})
	expectRedirect(t, resp, "/finance/")
	u, _ := url.Parse(srv.URL)
	for referer, want := range map[string]string{
		srv.URL + "/finance/deposits":           "/finance/deposits",
		"https://evil.example/finance/deposits": "/finance/",
		srv.URL + "/other":                      "/finance/",
	} {
		resp, _ := post(t, c, srv.URL+"/finance/scope", url.Values{"scope": {"personal"}}, "Referer", referer, "Host", u.Host)
		if resp.Header.Get("Location") != want {
			t.Errorf("referer %s → %q, want %q", referer, resp.Header.Get("Location"), want)
		}
	}
}
