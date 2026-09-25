package server

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"finance/internal/bonds"
)

func syncFixtureBonds(t *testing.T, srv testServer) {
	t.Helper()
	f, _ := os.Open("../../bonds/testdata/nbu.json")
	defer f.Close()
	list, err := bonds.ParseNBU(f)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bonds.SyncBonds(context.Background(), srv.DB, list, time.Now()); err != nil {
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
	for _, want := range []string{`id="lot-form"`, "UA4000190961", "Спільна — видно групі «Зоопарк»", "Додати ОВДП"} {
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
