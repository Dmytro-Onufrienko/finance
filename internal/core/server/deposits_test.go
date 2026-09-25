package server

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"finance/internal/core/security"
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

	// top-up, then a withdrawal dated in the future is rejected
	resp, _ = post(t, c, srv.URL+loc+"/ops", url.Values{"kind": {"topup"}, "date": {"2026-05-25"}, "amount": {"56"}})
	expectRedirect(t, resp, loc)
	resp, body = post(t, c, srv.URL+loc+"/ops", url.Values{"kind": {"withdraw"}, "date": {"2030-01-01"}, "amount": {"10"}})
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, "в майбутньому") {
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
	if _, err := security.CreateUser(context.Background(), srv.DB, "bob", pw, testParams); err != nil {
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

// The real case: a deposit created with default dates, then fixed and its
// past top-ups added.
func TestDepositEditAndTopUps(t *testing.T) {
	srv := newTestServer(t, "", map[string]string{"APP_ENV": "development"})
	c := login(t, srv)
	form := url.Values{
		"bank": {"monobank"}, "rate": {"16"}, "amount": {"1000"}, "open_date": {"2026-09-24"}, "end_date": {"2027-09-24"},
		"mode": {"payout"}, "tax": {"18"}, "levy": {"5"},
	}
	resp, _ := post(t, c, srv.URL+"/deposits", form)
	loc := resp.Header.Get("Location")

	// the edit form is on the page, prefilled
	_, body := get(t, c, srv.URL+loc)
	if !strings.Contains(body, `id="deposit-form"`) || !strings.Contains(body, `value="2026-09-24"`) || strings.Contains(body, "Імпорт з виписки") {
		t.Fatal("edit form missing or import still there")
	}

	// fix the dates
	form.Set("open_date", "2026-05-12")
	form.Set("end_date", "2028-05-12")
	resp, _ = post(t, c, srv.URL+loc, form, "HX-Request", "true")
	if resp.Header.Get("HX-Redirect") != loc {
		t.Fatalf("update: %d %q", resp.StatusCode, resp.Header.Get("HX-Redirect"))
	}
	// invalid edit comes back as the form fragment
	form.Set("end_date", "2026-01-01")
	resp, body = post(t, c, srv.URL+loc, form, "HX-Request", "true")
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, "пізніше дати відкриття") {
		t.Fatalf("bad update: %d", resp.StatusCode)
	}

	// top-ups: a past date is fine, the future isn't
	for _, day := range []string{"2026-05-25", "2026-05-29"} {
		resp, _ = post(t, c, srv.URL+loc+"/ops", url.Values{"kind": {"topup"}, "date": {day}, "amount": {"56"}})
		expectRedirect(t, resp, loc)
	}
	resp, body = post(t, c, srv.URL+loc+"/ops", url.Values{"kind": {"topup"}, "date": {"2099-01-01"}, "amount": {"56"}})
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, "в майбутньому") {
		t.Fatalf("future top-up: %d", resp.StatusCode)
	}

	var ids []int64
	rows, _ := srv.DB.Query(`SELECT id FROM deposit_operations ORDER BY op_date, id`)
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	if len(ids) != 3 {
		t.Fatalf("ops %d", len(ids))
	}
	// the opening operation can't be deleted (edit it instead); others can
	if resp, _ := post(t, c, srv.URL+loc+"/ops/"+itoa(ids[0])+"/delete", nil); resp.StatusCode != 404 {
		t.Fatalf("deleted the opening op: %d", resp.StatusCode)
	}
	resp, _ = post(t, c, srv.URL+loc+"/ops/"+itoa(ids[1])+"/delete", nil)
	expectRedirect(t, resp, loc)
	var n int
	srv.DB.QueryRow(`SELECT count(*) FROM deposit_operations`).Scan(&n)
	if n != 2 {
		t.Fatalf("ops after delete %d", n)
	}
}

func itoa(v int64) string { return strconv.FormatInt(v, 10) }

// Brokers sell bonds but don't take deposits.
func TestDepositBanksOnly(t *testing.T) {
	srv := newTestServer(t, "", map[string]string{"APP_ENV": "development"})
	c := login(t, srv)
	_, body := get(t, c, srv.URL+"/deposits")
	form := body[strings.Index(body, `id="deposit-form"`):]
	for _, broker := range []string{"ICU", "Інжур"} {
		if strings.Contains(form, `data-tui-selectbox-value="`+broker+`"`) {
			t.Errorf("deposit bank list offers broker %s", broker)
		}
	}
	if !strings.Contains(form, `data-tui-selectbox-value="monobank"`) {
		t.Error("deposit bank list misses monobank")
	}
	resp, body := post(t, c, srv.URL+"/deposits", url.Values{
		"bank": {"ICU"}, "rate": {"16"}, "amount": {"1000"}, "open_date": {"2026-05-12"}, "end_date": {"2027-05-12"},
		"mode": {"payout"}, "tax": {"18"}, "levy": {"5"},
	}, "HX-Request", "true")
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, "Оберіть банк зі списку") {
		t.Fatalf("broker accepted as a deposit bank: %d", resp.StatusCode)
	}
	// bonds still offer brokers
	if _, body := get(t, c, srv.URL+"/bonds"); !strings.Contains(body, `data-tui-selectbox-value="Інжур"`) {
		t.Error("bond form lost the brokers")
	}
}

// A top-up before the opening date explains how to fix it instead of just refusing.
func TestTopUpBeforeOpening(t *testing.T) {
	srv := newTestServer(t, "", map[string]string{"APP_ENV": "development"})
	c := login(t, srv)
	resp, _ := post(t, c, srv.URL+"/deposits", url.Values{
		"bank": {"monobank"}, "rate": {"16"}, "amount": {"1000"}, "open_date": {"2026-09-01"}, "end_date": {"2027-09-01"},
		"mode": {"payout"}, "tax": {"18"}, "levy": {"5"},
	})
	loc := resp.Header.Get("Location")
	if _, body := get(t, c, srv.URL+loc); strings.Contains(body, `min="2026-09-01"`) {
		t.Error("date picker must not be limited to the opening date")
	}
	resp, body := post(t, c, srv.URL+loc+"/ops", url.Values{"kind": {"topup"}, "date": {"2026-05-25"}, "amount": {"56"}})
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, "виправте дату в «Редагувати»") {
		t.Fatalf("before opening: %d", resp.StatusCode)
	}
}

func TestStatementFilterAndDelete(t *testing.T) {
	srv := newTestServer(t, "", map[string]string{"APP_ENV": "development"})
	c := login(t, srv)
	resp, _ := post(t, c, srv.URL+"/deposits", url.Values{
		"bank": {"monobank"}, "rate": {"16"}, "amount": {"1000"}, "open_date": {"2026-05-12"}, "end_date": {"2028-05-12"},
		"mode": {"payout"}, "tax": {"18"}, "levy": {"5"},
	})
	loc := resp.Header.Get("Location")
	post(t, c, srv.URL+loc+"/ops", url.Values{"kind": {"topup"}, "date": {"2026-05-25"}, "amount": {"56"}})

	// the statement column: from the filter to the side panel
	statement := func(b string) string {
		return b[strings.Index(b, `aria-label="Фільтр операцій"`):strings.Index(b, "<aside")]
	}
	_, body := get(t, c, srv.URL+loc+"?show=topups")
	table := statement(body)
	if strings.Contains(table, "Нарахування процентів") || !strings.Contains(table, "Поповнення депозиту") || !strings.Contains(table, "Відкриття депозиту") {
		t.Fatal("topups filter shows the wrong rows")
	}
	if strings.Count(table, `aria-label="Видалити операцію"`) != 1 {
		t.Fatalf("exactly one deletable row expected (the top-up, not the opening), got %d", strings.Count(table, `aria-label="Видалити операцію"`))
	}
	if _, body := get(t, c, srv.URL+loc+"?show=interest"); strings.Contains(statement(body), "Поповнення депозиту</td>") || !strings.Contains(statement(body), "Нарахування процентів") {
		t.Fatal("interest filter shows top-ups")
	}
	if resp, _ := get(t, c, srv.URL+loc+"?show=bogus"); resp.StatusCode != 200 {
		t.Fatal("unknown filter must fall back to all")
	}

	var opID int64
	srv.DB.QueryRow(`SELECT id FROM deposit_operations WHERE op_date = '2026-05-25'`).Scan(&opID)
	resp, _ = post(t, c, srv.URL+loc+"/ops/"+itoa(opID)+"/delete", url.Values{"show": {"topups"}})
	expectRedirect(t, resp, loc+"?show=topups")
	var n int
	srv.DB.QueryRow(`SELECT count(*) FROM deposit_operations`).Scan(&n)
	if n != 1 {
		t.Fatalf("ops after delete %d", n)
	}
}
