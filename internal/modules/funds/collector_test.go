package funds

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"finance/internal/core/database"
)

// source is a fake Inzhur site and Telegram channel.
type source struct {
	mu       sync.Mutex
	pages    map[string][]byte // request URI → body
	status   int               // non-zero: answer every request with it
	requests []string
}

func (s *source) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, r.URL.RequestURI())
	if r.Header.Get("User-Agent") != userAgent {
		http.Error(w, "no user agent", http.StatusForbidden)
		return
	}
	if s.status != 0 {
		w.WriteHeader(s.status)
		return
	}
	page, found := s.pages[r.URL.RequestURI()]
	if !found {
		http.NotFound(w, r)
		return
	}
	_, _ = w.Write(page)
}

type collectorTest struct {
	collector *Collector
	db        *sql.DB
	source    *source
	fund      Fund
}

// newCollectorTest: the REIT fund reads from a fake server; today is 2026-09-26.
func newCollectorTest(t *testing.T) collectorTest {
	t.Helper()
	ctx := context.Background()
	db, err := database.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := database.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	fake := &source{pages: map[string][]byte{}}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	mustExec(t, db, `INSERT INTO users(id, username, password_hash) VALUES (1, 'alice', 'x'), (2, 'bob', 'x')`)
	mustExec(t, db, `UPDATE funds SET price_source_url = '`+server.URL+`/offer/inzhur-reit', dividend_source_url = '`+server.URL+`/s/InzhurREIT'`)

	repository := NewRepository(db)
	collector := NewCollector(repository, slog.New(slog.NewTextHandler(io.Discard, nil)), kyiv)
	collector.Client.Backoff = time.Millisecond
	collector.PagePause = 0
	collector.Now = func() time.Time { return time.Date(2026, 9, 26, 12, 0, 0, 0, kyiv) }
	fund, err := repository.FundByCode(ctx, "inzhur_reit")
	if err != nil {
		t.Fatal(err)
	}
	return collectorTest{collector: collector, db: db, source: fake, fund: fund}
}

func mustExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func (ct collectorTest) count(t *testing.T, query string) int {
	t.Helper()
	var n int
	if err := ct.db.QueryRow(query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestCollectPrice(t *testing.T) {
	ct := newCollectorTest(t)
	ctx := context.Background()
	ct.source.pages["/offer/inzhur-reit"] = readFixture(t, "inzhur_reit_offer.html.gz")

	if run := ct.collector.CollectPrice(ctx, ct.fund); run.Status != FetchOK {
		t.Fatalf("first: %+v", run)
	}
	price, err := ct.collector.Repository.LatestPrice(ctx, ct.fund.ID, "2026-09-26")
	if err != nil || price != (Price{Date: "2026-09-26", BuyPrice: 116555, NAV: 116264, Source: SourceAuto}) {
		t.Fatalf("%+v %v", price, err)
	}
	if run := ct.collector.CollectPrice(ctx, ct.fund); run.Status != FetchNoChange {
		t.Fatalf("again: %+v", run)
	}

	// A person's price for the day wins.
	manual := Price{Date: "2026-09-26", BuyPrice: 117000, NAV: 116700}
	if err := ct.collector.Repository.SaveManualPrice(ctx, ct.fund.ID, 1, manual); err != nil {
		t.Fatal(err)
	}
	ct.collector.CollectPrice(ctx, ct.fund)
	if price, _ := ct.collector.Repository.LatestPrice(ctx, ct.fund.ID, "2026-09-26"); price.NAV != 116700 || price.Source != SourceManual {
		t.Fatalf("manual price overwritten: %+v", price)
	}
	if ct.count(t, `SELECT count(*) FROM fetch_runs WHERE kind = 'price'`) != 3 {
		t.Fatal("every run is logged")
	}
}

func TestCollectPriceRefusesAJump(t *testing.T) {
	ct := newCollectorTest(t)
	ctx := context.Background()
	ct.source.pages["/offer/inzhur-reit"] = readFixture(t, "inzhur_reit_offer.html.gz")
	// Yesterday 10,00: today's 11,6264 is +16%.
	mustExec(t, ct.db, `INSERT INTO fund_prices(fund_id, price_date, buy_price_e4, nav_e4, source) VALUES (?, '2026-09-25', 100250, 100000, 'auto')`, ct.fund.ID)
	run := ct.collector.CollectPrice(ctx, ct.fund)
	if run.Status != FetchSuspicious || ct.count(t, `SELECT count(*) FROM fund_prices WHERE price_date = '2026-09-26'`) != 0 {
		t.Fatalf("%+v", run)
	}
	last, err := ct.collector.Repository.LastRun(ctx, ct.fund.ID, FetchPrice)
	if err != nil || last.Status != FetchSuspicious || last.Suspicious.NAV != 116264 || last.Suspicious.BuyPrice != 116555 {
		t.Fatalf("the price waits for confirmation: %+v %v", last, err)
	}
}

func TestCollectPriceFailures(t *testing.T) {
	ct := newCollectorTest(t)
	ctx := context.Background()

	ct.source.pages["/offer/inzhur-reit"] = readFixture(t, "inzhur_reit_offer_broken.html")
	if run := ct.collector.CollectPrice(ctx, ct.fund); run.Status != FetchParseError {
		t.Fatalf("broken page: %+v", run)
	}

	ct.source.status = http.StatusBadGateway
	ct.source.requests = nil
	if run := ct.collector.CollectPrice(ctx, ct.fund); run.Status != FetchHTTPError || len(ct.source.requests) != 3 {
		t.Fatalf("502: %+v after %d requests", run, len(ct.source.requests))
	}

	ct.source.status = http.StatusNotFound
	ct.source.requests = nil
	if run := ct.collector.CollectPrice(ctx, ct.fund); run.Status != FetchHTTPError || len(ct.source.requests) != 1 {
		t.Fatalf("404 is not retried: %+v after %d requests", run, len(ct.source.requests))
	}
	if ct.count(t, `SELECT count(*) FROM fund_prices`) != 0 {
		t.Fatal("nothing is stored from a failure")
	}
}

func TestResponseSizeLimit(t *testing.T) {
	ct := newCollectorTest(t)
	ct.source.pages["/offer/inzhur-reit"] = []byte(strings.Repeat("x", maxResponseSize+1))
	if run := ct.collector.CollectPrice(context.Background(), ct.fund); run.Status != FetchHTTPError || !strings.Contains(run.Message, "larger than") {
		t.Fatalf("%+v", run)
	}
}

func TestCollectDividends(t *testing.T) {
	ct := newCollectorTest(t)
	ctx := context.Background()
	ct.source.pages["/s/InzhurREIT"] = readFixture(t, "telegram_2026-09.html.gz")

	// Due between the 10th and the 25th while last month's is unknown.
	ct.collector.Now = func() time.Time { return time.Date(2026, 9, 12, 10, 15, 0, 0, kyiv) }
	if !ct.collector.dividendDue(ctx, ct.fund) {
		t.Fatal("august should be due on 12.09")
	}
	if run := ct.collector.CollectDividends(ctx, ct.fund); run.Status != FetchOK || !strings.Contains(run.Message, "2026-08") {
		t.Fatalf("%+v", run)
	}
	dividends, _ := ct.collector.Repository.Dividends(ctx, ct.fund.ID)
	want := Dividend{
		Period: "2026-08", PayoutDate: "2026-09-10", GrossPerCertificate: 930, NetPerCertificate: 800,
		Source: SourceAuto, SourceURL: "https://t.me/InzhurREIT/1457",
	}
	if len(dividends) != 1 || dividends[0] != want {
		t.Fatalf("%+v", dividends)
	}
	if ct.collector.dividendDue(ctx, ct.fund) {
		t.Fatal("found: no more searching this month")
	}
	if run := ct.collector.CollectDividends(ctx, ct.fund); run.Status != FetchNoChange {
		t.Fatalf("again: %+v", run)
	}

	// A person's correction wins.
	if err := ct.collector.Repository.SaveManualDividend(ctx, ct.fund, 2, Dividend{Period: "2026-08", GrossPerCertificate: 931}); err != nil {
		t.Fatal(err)
	}
	ct.collector.CollectDividends(ctx, ct.fund)
	if dividends, _ := ct.collector.Repository.Dividends(ctx, ct.fund.ID); dividends[0].GrossPerCertificate != 931 || dividends[0].Source != SourceManual {
		t.Fatalf("manual dividend overwritten: %+v", dividends[0])
	}

	ct.collector.Now = func() time.Time { return time.Date(2026, 10, 26, 10, 15, 0, 0, kyiv) }
	if ct.collector.dividendDue(ctx, ct.fund) {
		t.Fatal("after the 25th the search stops")
	}
}

func TestBackfillDividends(t *testing.T) {
	ct := newCollectorTest(t)
	ctx := context.Background()
	if run := ct.collector.BackfillDividends(ctx, ct.fund); run.Status != FetchNoChange || len(ct.source.requests) != 0 {
		t.Fatalf("no deposits, no history needed: %+v", run)
	}
	mustExec(t, ct.db, `INSERT INTO fund_deposits(owner_id, fund_id, deposit_date, amount, price_e4, price_source) VALUES (1, ?, '2026-01-15', 153000, 116200, 'manual')`, ct.fund.ID)

	september, april, november := readFixture(t, "telegram_2026-09.html.gz"), readFixture(t, "telegram_2026-04.html.gz"), readFixture(t, "telegram_2025-11.html.gz")
	firstOf := func(page []byte) string { return strconv.FormatInt(ParseChannelPage(page)[0].ID, 10) }
	ct.source.pages["/s/InzhurREIT"] = september
	ct.source.pages["/s/InzhurREIT?before="+firstOf(september)] = april
	ct.source.pages["/s/InzhurREIT?before="+firstOf(april)] = november // older than the deposit: the last page

	run := ct.collector.BackfillDividends(ctx, ct.fund)
	if run.Status != FetchOK || len(ct.source.requests) != 3 {
		t.Fatalf("%+v after %v", run, ct.source.requests)
	}
	if !strings.Contains(run.Message, "2026-08") || !strings.Contains(run.Message, "2026-03") || !strings.Contains(run.Message, "не розпізнано: https://t.me/InzhurREIT/1041") {
		t.Fatalf("message %q", run.Message)
	}
	if ct.count(t, `SELECT count(*) FROM fund_dividends`) != 2 {
		t.Fatal("two months stored")
	}
}
