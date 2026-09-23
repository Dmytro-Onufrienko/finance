package server

import (
	"net/url"
	"strings"
	"testing"
)

// The demo chart (and /dev/ui) exist only in development.
func TestDashboardDemoChartDevOnly(t *testing.T) {
	for env, wantChart := range map[string]bool{"development": true, "production": false} {
		t.Run(env, func(t *testing.T) {
			srv := newTestServer(t, "", map[string]string{"APP_ENV": env})
			c := browser(t)
			// prod cookies are Secure (not sent over plain-HTTP httptest), so read the
			// dashboard with the cookie value set manually.
			resp, _ := post(t, c, srv.URL+"/register", url.Values{"username": {"alice"}, "password": {pw}, "confirm": {pw}})
			var cookie string
			for _, ck := range resp.Cookies() {
				cookie = ck.Name + "=" + ck.Value
			}
			resp, body := get(t, c, srv.URL+"/", "Cookie", cookie)
			if resp.StatusCode != 200 {
				t.Fatalf("dashboard: %d", resp.StatusCode)
			}
			for _, want := range []string{"Мій Портфель", "Тут з&#39;явиться статистика вашого портфеля", "скоро", "Вийти"} {
				if !strings.Contains(body, want) {
					t.Errorf("dashboard missing %q", want)
				}
			}
			if got := strings.Contains(body, "data-chart="); got != wantChart {
				t.Errorf("demo chart present = %v, want %v", got, wantChart)
			}
			if resp, _ := get(t, c, srv.URL+"/dev/ui"); (resp.StatusCode == 200) != wantChart {
				t.Errorf("/dev/ui status %d in %s", resp.StatusCode, env)
			}
		})
	}
}
