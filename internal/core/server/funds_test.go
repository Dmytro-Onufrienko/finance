package server

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"finance/internal/core/security"
)

func loginAs(t *testing.T, srv testServer, username string) *http.Client {
	t.Helper()
	c := browser(t)
	resp, _ := post(t, c, srv.URL+"/login", url.Values{"username": {username}, "password": {pw}})
	expectRedirect(t, resp, "/")
	return c
}

func mustContain(t *testing.T, body string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(body, want) {
			t.Errorf("page missing %q", want)
		}
	}
}

func TestFundFlow(t *testing.T) {
	srv := newTestServer(t, "", map[string]string{"APP_ENV": "development"})
	c := login(t, srv)

	resp, body := get(t, c, srv.URL+"/inzhur")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("empty page: %d", resp.StatusCode)
	}
	mustContain(t, body, "Inzhur REIT", "Додайте перше поповнення", `href="/inzhur"`)

	// No price of the day yet: the price has to be typed in.
	resp, body = post(t, c, srv.URL+"/inzhur/reit/deposits", url.Values{"date": {"2026-07-01"}, "amount": {"1530"}}, "HX-Request", "true")
	if resp.StatusCode != http.StatusUnprocessableEntity || strings.Contains(body, "<html") {
		t.Fatalf("no price: %d", resp.StatusCode)
	}
	mustContain(t, body, "ціни з сайту немає", `value="1530"`)

	// 1530 ₴ at 11,62: 131 certificates, 7,78 ₴ left on the account.
	resp, _ = post(t, c, srv.URL+"/inzhur/reit/deposits", url.Values{"date": {"2026-07-01"}, "amount": {"1530"}, "price": {"11,62"}}, "HX-Request", "true")
	if resp.StatusCode != http.StatusNoContent || resp.Header.Get("HX-Redirect") != "/inzhur/reit" {
		t.Fatalf("create: %d %q", resp.StatusCode, resp.Header.Get("HX-Redirect"))
	}
	_, body = get(t, c, srv.URL+"/inzhur/reit")
	mustContain(t, body, "1\u00a0530\u00a0₴", ">131<", "7,78\u00a0₴", "11,62\u00a0₴", "вручну", "за ціною поповнення")

	// The Overview counts the fund: its value is in the capital at work.
	_, body = get(t, c, srv.URL+"/")
	mustContain(t, body, "Inzhur REIT", `href="/inzhur/reit"`, "131 сертифікатів", "ОВДП + депозити + фонди")

	// With a collected price of the day, the price field may stay empty.
	srv.DB.Exec(`INSERT INTO fund_prices(fund_id, price_date, buy_price_e4, nav_e4, source) VALUES (1, '2026-08-10', 116300, 116000, 'auto')`)
	resp, _ = post(t, c, srv.URL+"/inzhur/reit/deposits", url.Values{"date": {"2026-08-10"}, "amount": {"1000"}})
	expectRedirect(t, resp, "/inzhur/reit")
	var price int64
	var priceSource string
	srv.DB.QueryRow(`SELECT price_e4, price_source FROM fund_deposits WHERE deposit_date = '2026-08-10'`).Scan(&price, &priceSource)
	if price != 116300 || priceSource != "auto" {
		t.Fatalf("auto price %d %s", price, priceSource)
	}

	// A July dividend typed in by hand: 131 × 0,0930 → 10,47 after tax.
	resp, _ = post(t, c, srv.URL+"/inzhur/reit/dividends", url.Values{"period": {"2026-07"}, "gross": {"0,0930"}})
	expectRedirect(t, resp, "/inzhur/reit")
	_, body = get(t, c, srv.URL+"/inzhur/reit")
	mustContain(t, body, "Історія дивідендів", "липень 2026", "10,47\u00a0₴", "вручну · alice")

	// Settings and a reconciliation are the user's own.
	resp, _ = post(t, c, srv.URL+"/inzhur/reit/settings", url.Values{"auto_reinvest": {"1"}}, "HX-Request", "true")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("settings: %d", resp.StatusCode)
	}
	resp, _ = post(t, c, srv.URL+"/inzhur/reit/reconciliations", url.Values{"date": {"2026-08-11"}, "certificates": {"217"}})
	expectRedirect(t, resp, "/inzhur/reit")
	var reinvest, reconciled int
	srv.DB.QueryRow(`SELECT auto_reinvest FROM user_fund_settings`).Scan(&reinvest)
	srv.DB.QueryRow(`SELECT certificates FROM fund_reconciliations`).Scan(&reconciled)
	if reinvest != 1 || reconciled != 217 {
		t.Fatalf("settings %d, reconciliation %d", reinvest, reconciled)
	}

	// Editing and deleting a deposit.
	var id int64
	srv.DB.QueryRow(`SELECT id FROM fund_deposits WHERE deposit_date = '2026-07-01'`).Scan(&id)
	depositURL := srv.URL + "/inzhur/reit/deposits/" + strconv.FormatInt(id, 10)
	_, body = get(t, c, depositURL)
	mustContain(t, body, `value="1530"`, `value="11,62"`, "Видалити поповнення")
	resp, _ = post(t, c, depositURL, url.Values{"date": {"2026-07-01"}, "amount": {"1600"}, "price": {"11,62"}})
	expectRedirect(t, resp, "/inzhur/reit")
	resp, _ = post(t, c, depositURL+"/delete", url.Values{})
	expectRedirect(t, resp, "/inzhur/reit")
	var left int
	srv.DB.QueryRow(`SELECT count(*) FROM fund_deposits`).Scan(&left)
	if left != 1 {
		t.Fatalf("%d deposits left", left)
	}
}

// Deposits are private: another user can neither see nor change them. In
// the group view the totals include them, the rows don't.
func TestFundDepositsArePrivate(t *testing.T) {
	srv := newTestServer(t, "", map[string]string{"APP_ENV": "development"})
	if _, err := security.CreateUser(context.Background(), srv.DB, "bob", pw, testParams); err != nil {
		t.Fatal(err)
	}
	alice, bob := login(t, srv), loginAs(t, srv, "bob")
	resp, _ := post(t, alice, srv.URL+"/inzhur/reit/deposits", url.Values{"date": {"2026-07-01"}, "amount": {"1530"}, "price": {"11,62"}, "note": {"alice's"}})
	expectRedirect(t, resp, "/inzhur/reit")
	var id int64
	srv.DB.QueryRow(`SELECT id FROM fund_deposits`).Scan(&id)
	aliceDeposit := srv.URL + "/inzhur/reit/deposits/" + strconv.FormatInt(id, 10)

	for name, request := range map[string]func() *http.Response{
		"view": func() *http.Response { r, _ := get(t, bob, aliceDeposit); return r },
		"update": func() *http.Response {
			r, _ := post(t, bob, aliceDeposit, url.Values{"date": {"2026-07-01"}, "amount": {"1"}, "price": {"1"}})
			return r
		},
		"delete": func() *http.Response { r, _ := post(t, bob, aliceDeposit+"/delete", url.Values{}); return r },
	} {
		if status := request().StatusCode; status != http.StatusNotFound {
			t.Errorf("bob can %s alice's deposit: %d", name, status)
		}
	}
	var amount int64
	srv.DB.QueryRow(`SELECT amount FROM fund_deposits WHERE id = ?`, id).Scan(&amount)
	if amount != 153000 {
		t.Fatalf("alice's deposit changed: %d", amount)
	}
	if _, body := get(t, bob, srv.URL+"/inzhur/reit"); strings.Contains(body, "alice&#39;s") || strings.Contains(body, "1\u00a0530\u00a0₴") {
		t.Fatal("bob sees alice's deposit")
	}

	// One group: bob's group view sums alice's holding, without her rows.
	srv.DB.Exec(`INSERT INTO groups(id, name) VALUES (7, 'Зоопарк')`)
	srv.DB.Exec(`UPDATE users SET group_id = 7`)
	_, body := get(t, bob, srv.URL+"/inzhur/reit")
	mustContain(t, body, "Група «Зоопарк» разом: alice, bob", "1\u00a0530\u00a0₴", "Мої поповнення")
	if strings.Contains(body, "alice&#39;s") || strings.Contains(body, "/deposits/"+strconv.FormatInt(id, 10)) {
		t.Fatal("bob's group view lists alice's deposit")
	}
}

// A price jump from the collector waits for a person to confirm it.
func TestFundPriceConfirmation(t *testing.T) {
	srv := newTestServer(t, "", map[string]string{"APP_ENV": "development"})
	c := login(t, srv)
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	srv.DB.Exec(`INSERT INTO fetch_runs(fund_id, kind, started_at, finished_at, status, message, nav_e4, buy_price_e4)
		VALUES (1, 'price', ?, ?, 'suspicious', 'ВЧА 10,00 ₴ → 11,6264 ₴', 116264, 116555)`, now, now)
	_, body := get(t, c, srv.URL+"/inzhur/reit")
	mustContain(t, body, "Підозріла зміна ціни", "Підтвердити 11,6264\u00a0₴", `name="run_id"`)

	resp, _ := post(t, c, srv.URL+"/inzhur/reit/prices/confirm", url.Values{"run_id": {"999"}})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("a stale confirmation: %d", resp.StatusCode)
	}
	var runID string
	srv.DB.QueryRow(`SELECT id FROM fetch_runs`).Scan(&runID)
	resp, _ = post(t, c, srv.URL+"/inzhur/reit/prices/confirm", url.Values{"run_id": {runID}})
	expectRedirect(t, resp, "/inzhur/reit")
	_, body = get(t, c, srv.URL+"/inzhur/reit")
	if strings.Contains(body, "Підозріла зміна ціни") {
		t.Fatal("confirmed, still asking")
	}
	mustContain(t, body, "11,6264\u00a0₴", "вручну · alice")
}
