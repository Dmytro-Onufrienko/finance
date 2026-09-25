package server

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"finance/internal/core/security"
	"finance/internal/bonds"
)

// login signs alice in and returns a cookie-carrying client (dev: non-Secure cookie).
func login(t *testing.T, srv testServer) *http.Client {
	t.Helper()
	c := browser(t)
	resp, _ := post(t, c, srv.URL+"/login", url.Values{"username": {"alice"}, "password": {pw}})
	expectRedirect(t, resp, "/")
	return c
}

func TestDashboardEmpty(t *testing.T) {
	for env, devUI := range map[string]bool{"development": true, "production": false} {
		t.Run(env, func(t *testing.T) {
			srv := newTestServer(t, "", map[string]string{"APP_ENV": env})
			c := browser(t)
			resp, _ := post(t, c, srv.URL+"/login", url.Values{"username": {"alice"}, "password": {pw}})
			var cookie string
			for _, ck := range resp.Cookies() { // prod cookie is Secure: pass it manually over http
				cookie = ck.Name + "=" + ck.Value
			}
			resp, body := get(t, c, srv.URL+"/bonds", "Cookie", cookie)
			if resp.StatusCode != 200 || !strings.Contains(body, "Тут з&#39;явиться ваш портфель ОВДП") || !strings.Contains(body, "Вийти") {
				t.Fatalf("dashboard: %d", resp.StatusCode)
			}
			if strings.Contains(body, `name="scope"`) {
				t.Error("scope switch shown to a user without a group")
			}
			if resp, _ := get(t, c, srv.URL+"/dev/ui"); (resp.StatusCode == 200) != devUI {
				t.Errorf("/dev/ui status %d in %s", resp.StatusCode, env)
			}
		})
	}
}

func TestDashboardScopes(t *testing.T) {
	ctx := context.Background()
	srv := newTestServer(t, "", map[string]string{"APP_ENV": "development"})
	// alice (seeded) and bob in group "Зоопарк"; NBU fixture bonds
	for _, q := range []string{
		`INSERT INTO groups(id, name) VALUES (7, 'Зоопарк')`,
		`UPDATE users SET group_id = 7 WHERE username = 'alice'`,
	} {
		if _, err := srv.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	bobID, err := security.CreateUser(ctx, srv.DB, "bob", pw, testParams)
	if err != nil {
		t.Fatal(err)
	}
	srv.DB.Exec(`UPDATE users SET group_id = 7 WHERE id = ?`, bobID)
	var aliceID int64
	srv.DB.QueryRow(`SELECT id FROM users WHERE username = 'alice'`).Scan(&aliceID)

	f, _ := os.Open("../../bonds/testdata/nbu.json")
	list, err := bonds.ParseNBU(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bonds.SyncBonds(ctx, srv.DB, list, time.Now()); err != nil {
		t.Fatal(err)
	}
	lot := bonds.LotInput{ISIN: "UA4000190961", Quantity: 3, Price: 103000, PurchaseDate: "2025-03-10", Funding: bonds.FundingSavings}
	lot.Bank = "ПриватБанк" // alice, personal
	if _, err := bonds.CreateLot(ctx, srv.DB, bonds.Viewer{UserID: aliceID, GroupID: 7}, lot); err != nil {
		t.Fatal(err)
	}
	lot.Bank, lot.Shared, lot.Quantity = "Sens Bank", true, 5 // bob, shared with the group
	if _, err := bonds.CreateLot(ctx, srv.DB, bonds.Viewer{UserID: bobID, GroupID: 7}, lot); err != nil {
		t.Fatal(err)
	}

	c := login(t, srv)
	// default view for a group member: shared
	_, body := get(t, c, srv.URL+"/bonds")
	// (bank names also appear in the add-form select, so lots are told apart by quantity)
	for _, want := range []string{"Зоопарк", "bob", "5 шт.", "UA4000190961", "Виплати на 12 місяців", `data-chart="bar"`} {
		if !strings.Contains(body, want) {
			t.Errorf("shared view missing %q", want)
		}
	}
	if strings.Contains(body, "3 шт.") {
		t.Error("shared view shows alice's personal lot")
	}

	// switch to personal
	resp, _ := post(t, c, srv.URL+"/scope", url.Values{"scope": {"personal"}})
	expectRedirect(t, resp, "/")
	_, body = get(t, c, srv.URL+"/bonds")
	if !strings.Contains(body, "3 шт.") || strings.Contains(body, "5 шт.") {
		t.Error("personal view shows the wrong lots")
	}
	if resp, _ := post(t, c, srv.URL+"/scope", url.Values{"scope": {"everything"}}); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("bad scope accepted: %d", resp.StatusCode)
	}
}
