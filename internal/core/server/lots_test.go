package server

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"finance/internal/core/security"
	"finance/internal/modules/bonds"
)

func syncFixtureBonds(t *testing.T, srv testServer) {
	t.Helper()
	f, _ := os.Open("../../modules/bonds/testdata/nbu.json")
	defer f.Close()
	list, err := bonds.ParseNBUResponse(f)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bonds.NewRepository(srv.DB).SyncBonds(context.Background(), list, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestCreateLot(t *testing.T) {
	srv := newTestServer(t, "", map[string]string{"APP_ENV": "development"})
	syncFixtureBonds(t, srv)
	srv.DB.Exec(`INSERT INTO groups(id, name) VALUES (7, 'Зоопарк')`)
	srv.DB.Exec(`UPDATE users SET group_id = 7`)
	c := login(t, srv)

	// the dashboard carries the form with NBU bonds and the group checkbox
	_, body := get(t, c, srv.URL+"/bonds")
	for _, want := range []string{`id="purchase-form"`, "UA4000190961", "Спільна — видно групі «Зоопарк»", "Додати ОВДП"} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard form missing %q", want)
		}
	}

	valid := url.Values{
		"isin": {"UA4000190961"}, "bank": {"ICU"}, "quantity": {"9"}, "price": {"1 090,50"},
		"fee": {""}, "purchase_date": {"2025-03-10"}, "funding": {"payouts"}, "note": {"перша"},
	}

	// validation: htmx gets the form back with 422 and field messages
	bad := url.Values{"isin": {"UA0000000000"}, "quantity": {"0"}, "price": {"abc"}, "purchase_date": {"2999-01-01"}, "funding": {"x"}}
	resp, body := post(t, c, srv.URL+"/bonds", bad, "HX-Request", "true")
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("invalid form: %d", resp.StatusCode)
	}
	for _, want := range []string{"Такої ОВДП немає", "Оберіть банк", "Ціле число від 1", "Вкажіть ціну", "в майбутньому", "джерело коштів"} {
		if !strings.Contains(body, want) {
			t.Errorf("error %q missing", want)
		}
	}
	if strings.Contains(body, "<html") {
		t.Error("htmx error response must be the form fragment, not a page")
	}
	// entered values survive the round-trip
	if !strings.Contains(body, `value="abc"`) {
		t.Error("price input not preserved")
	}

	// valid, personal (no "shared") via htmx → HX-Redirect home
	resp, _ = post(t, c, srv.URL+"/bonds", valid, "HX-Request", "true")
	if resp.StatusCode != http.StatusNoContent || resp.Header.Get("HX-Redirect") != "/bonds" {
		t.Fatalf("create: %d %q", resp.StatusCode, resp.Header.Get("HX-Redirect"))
	}
	// valid, shared, plain POST → 303
	valid.Set("shared", "1")
	valid.Set("bank", "Sens Bank")
	valid.Set("quantity", "4")
	resp, _ = post(t, c, srv.URL+"/bonds", valid)
	expectRedirect(t, resp, "/bonds")

	var price, qty int64
	var funding, note string
	srv.DB.QueryRow(`SELECT price, quantity, funding, note FROM bond_lots WHERE bank = 'ICU'`).Scan(&price, &qty, &funding, &note)
	if price != 109050 || qty != 9 || funding != "payouts" || note != "перша" {
		t.Fatalf("stored %d %d %s %q", price, qty, funding, note)
	}
	var personal, shared int
	srv.DB.QueryRow(`SELECT count(*) FILTER (WHERE group_id IS NULL), count(*) FILTER (WHERE group_id = 7) FROM bond_lots`).Scan(&personal, &shared)
	if personal != 1 || shared != 1 {
		t.Fatalf("personal %d shared %d", personal, shared)
	}

	// shared view shows the shared one; personal view the ICU one
	_, body = get(t, c, srv.URL+"/bonds")
	if !strings.Contains(body, "4 шт.") || strings.Contains(body, "9 шт.") {
		t.Error("shared view content")
	}
}

func TestCreateLotPurchaseAfterMaturity(t *testing.T) {
	srv := newTestServer(t, "", map[string]string{"APP_ENV": "development"})
	srv.DB.Exec(`INSERT INTO bonds(isin, nominal, rate_bp, maturity_date, synced_at) VALUES ('UA4000000099', 100000, 1500, '2025-06-01', '')`)
	c := login(t, srv)
	resp, body := post(t, c, srv.URL+"/bonds", url.Values{
		"isin": {"UA4000000099"}, "bank": {"ICU"}, "quantity": {"1"}, "price": {"1000"},
		"purchase_date": {"2025-06-01"}, "funding": {"savings"},
	}, "HX-Request", "true")
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, "вже погашено") {
		t.Fatalf("%d", resp.StatusCode)
	}
}

// Валерія forgot the kopecks in the price: the purchase is edited in place,
// a sale stays as it was, and only the group can reach a shared one.
func TestEditPurchase(t *testing.T) {
	srv := newTestServer(t, "", map[string]string{"APP_ENV": "development"})
	syncFixtureBonds(t, srv)
	c := login(t, srv)
	purchase := url.Values{
		"isin": {"UA4000190961"}, "bank": {"ICU"}, "quantity": {"9"}, "price": {"1090"},
		"purchase_date": {"2025-03-10"}, "funding": {"savings"},
	}
	resp, _ := post(t, c, srv.URL+"/bonds", purchase)
	expectRedirect(t, resp, "/bonds")
	var id int64
	srv.DB.QueryRow(`SELECT id FROM bond_lots`).Scan(&id)
	editURL := srv.URL + "/bonds/" + strconv.FormatInt(id, 10)

	_, body := get(t, c, srv.URL+"/bonds")
	if !strings.Contains(body, `href="/bonds/`+strconv.FormatInt(id, 10)+`"`) {
		t.Error("card has no edit link")
	}
	srv.DB.Exec(`UPDATE bond_lots SET sold_at = '2025-09-01', sale_amount = 999900`)
	_, body = get(t, c, editURL)
	for _, want := range []string{"Редагувати ОВДП", `value="1090"`, `action="/bonds/` + strconv.FormatInt(id, 10) + `"`, "Видалити покупку"} {
		if !strings.Contains(body, want) {
			t.Errorf("edit page missing %q", want)
		}
	}

	purchase.Set("price", "1090,57")
	resp, _ = post(t, c, editURL, purchase, "HX-Request", "true")
	if resp.StatusCode != http.StatusNoContent || resp.Header.Get("HX-Redirect") != "/bonds" {
		t.Fatalf("update: %d", resp.StatusCode)
	}
	var price, saleAmount int64
	var soldAt string
	srv.DB.QueryRow(`SELECT price, sold_at, sale_amount FROM bond_lots WHERE id = ?`, id).Scan(&price, &soldAt, &saleAmount)
	if price != 109057 || soldAt != "2025-09-01" || saleAmount != 999900 {
		t.Fatalf("stored price %d, sale %s %d", price, soldAt, saleAmount)
	}

	purchase.Set("price", "")
	resp, body = post(t, c, editURL, purchase, "HX-Request", "true")
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, "Вкажіть ціну") {
		t.Fatalf("invalid update: %d", resp.StatusCode)
	}

	// someone else's personal purchase doesn't exist for this user
	var ownerID int64
	srv.DB.QueryRow(`SELECT owner_id FROM bond_lots`).Scan(&ownerID)
	otherID, err := security.CreateUser(context.Background(), srv.DB, "bob", "correct horse battery", testParams)
	if err != nil {
		t.Fatal(err)
	}
	srv.DB.Exec(`UPDATE bond_lots SET owner_id = ?`, otherID)
	if resp, _ := get(t, c, editURL); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("foreign purchase: %d", resp.StatusCode)
	}
	srv.DB.Exec(`UPDATE bond_lots SET owner_id = ?`, ownerID)

	resp, _ = post(t, c, editURL+"/delete", url.Values{})
	expectRedirect(t, resp, "/bonds")
	var count int
	srv.DB.QueryRow(`SELECT count(*) FROM bond_lots`).Scan(&count)
	if count != 0 {
		t.Fatal("not deleted")
	}
}
