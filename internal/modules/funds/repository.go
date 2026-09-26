package funds

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"finance/internal/modules/common/money"
)

var ErrNotFound = errors.New("not found")

// Repository is the SQL of the module (tables funds, fund_prices,
// fund_dividends, fund_deposits, user_fund_settings, fund_reconciliations,
// fetch_runs).
type Repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) *Repository { return &Repository{db: db} }

const fundColumns = `id, code, name, provider, has_dividends, dividend_day, dividend_tax_bp, price_source_url, dividend_source_url`

func scanFund(row interface{ Scan(...any) error }) (Fund, error) {
	var f Fund
	err := row.Scan(&f.ID, &f.Code, &f.Name, &f.Provider, &f.HasDividends, &f.DividendDay, &f.DividendTaxRate,
		&f.PriceSourceURL, &f.DividendSourceURL)
	return f, err
}

// ActiveFunds are the funds whose data is collected.
func (r *Repository) ActiveFunds(ctx context.Context) ([]Fund, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+fundColumns+` FROM funds WHERE active = 1 ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // read-only
	var funds []Fund
	for rows.Next() {
		fund, err := scanFund(rows)
		if err != nil {
			return nil, err
		}
		funds = append(funds, fund)
	}
	return funds, rows.Err()
}

func (r *Repository) FundByCode(ctx context.Context, code string) (Fund, error) {
	fund, err := scanFund(r.db.QueryRowContext(ctx, `SELECT `+fundColumns+` FROM funds WHERE code = ?`, code))
	if errors.Is(err, sql.ErrNoRows) {
		return fund, ErrNotFound
	}
	return fund, err
}

// --- prices ---

// Prices of a fund, oldest first.
func (r *Repository) Prices(ctx context.Context, fundID int64) ([]Price, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT price_date, buy_price_e4, nav_e4, source FROM fund_prices
		WHERE fund_id = ? ORDER BY price_date`, fundID)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // read-only
	var prices []Price
	for rows.Next() {
		var p Price
		if err := rows.Scan(&p.Date, &p.BuyPrice, &p.NAV, &p.Source); err != nil {
			return nil, err
		}
		prices = append(prices, p)
	}
	return prices, rows.Err()
}

// LatestPrice is the newest price on or before the date.
func (r *Repository) LatestPrice(ctx context.Context, fundID int64, date string) (Price, error) {
	var p Price
	err := r.db.QueryRowContext(ctx, `SELECT price_date, buy_price_e4, nav_e4, source FROM fund_prices
		WHERE fund_id = ? AND price_date <= ? ORDER BY price_date DESC LIMIT 1`, fundID, date).
		Scan(&p.Date, &p.BuyPrice, &p.NAV, &p.Source)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

// SaveCollectedPrice stores the day's price unless a manual one is there.
// changed is false when nothing was written.
func (r *Repository) SaveCollectedPrice(ctx context.Context, fundID int64, date string, price SitePrice) (changed bool, err error) {
	result, err := r.db.ExecContext(ctx, `INSERT INTO fund_prices(fund_id, price_date, buy_price_e4, nav_e4, source, raw_snippet)
		VALUES (?, ?, ?, ?, 'auto', ?)
		ON CONFLICT (fund_id, price_date) DO UPDATE SET buy_price_e4 = excluded.buy_price_e4, nav_e4 = excluded.nav_e4,
			raw_snippet = excluded.raw_snippet, fetched_at = excluded.fetched_at
		WHERE fund_prices.source = 'auto'
			AND (fund_prices.buy_price_e4 <> excluded.buy_price_e4 OR fund_prices.nav_e4 <> excluded.nav_e4)`,
		fundID, date, price.BuyPrice, price.NAV, truncate(price.Snippet, 500))
	return rowsChanged(result, err)
}

// SaveManualPrice enters or corrects the price of a day; it wins over the collector.
func (r *Repository) SaveManualPrice(ctx context.Context, fundID, userID int64, price Price) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO fund_prices(fund_id, price_date, buy_price_e4, nav_e4, source, updated_by)
		VALUES (?, ?, ?, ?, 'manual', ?)
		ON CONFLICT (fund_id, price_date) DO UPDATE SET buy_price_e4 = excluded.buy_price_e4, nav_e4 = excluded.nav_e4,
			source = 'manual', updated_by = excluded.updated_by, raw_snippet = '',
			fetched_at = strftime('%Y-%m-%dT%H:%M:%fZ','now')`,
		fundID, price.Date, price.BuyPrice, price.NAV, userID)
	return err
}

// --- dividends ---

// Dividends of a fund, oldest first.
func (r *Repository) Dividends(ctx context.Context, fundID int64) ([]Dividend, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT period, payout_date, gross_per_cert_e4, coalesce(net_per_cert_e4, 0), source, source_url
		FROM fund_dividends WHERE fund_id = ? ORDER BY period`, fundID)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // read-only
	var dividends []Dividend
	for rows.Next() {
		var d Dividend
		if err := rows.Scan(&d.Period, &d.PayoutDate, &d.GrossPerCertificate, &d.NetPerCertificate, &d.Source, &d.SourceURL); err != nil {
			return nil, err
		}
		dividends = append(dividends, d)
	}
	return dividends, rows.Err()
}

// SaveCollectedDividend stores an announcement unless a manual value is there.
func (r *Repository) SaveCollectedDividend(ctx context.Context, fund Fund, announcement DividendAnnouncement) (changed bool, err error) {
	result, err := r.db.ExecContext(ctx, `INSERT INTO fund_dividends(fund_id, period, payout_date, gross_per_cert_e4, net_per_cert_e4, source, source_url)
		VALUES (?, ?, ?, ?, nullif(?, 0), 'auto', ?)
		ON CONFLICT (fund_id, period) DO UPDATE SET gross_per_cert_e4 = excluded.gross_per_cert_e4,
			net_per_cert_e4 = excluded.net_per_cert_e4, source_url = excluded.source_url,
			updated_at = strftime('%Y-%m-%dT%H:%M:%fZ','now')
		WHERE fund_dividends.source = 'auto' AND (fund_dividends.gross_per_cert_e4 <> excluded.gross_per_cert_e4
			OR fund_dividends.net_per_cert_e4 IS NOT excluded.net_per_cert_e4)`,
		fund.ID, announcement.Period, PayoutDate(announcement.Period, fund.DividendDay),
		announcement.GrossPerCertificate, announcement.NetPerCertificate, announcement.PostURL)
	return rowsChanged(result, err)
}

// SaveManualDividend enters or corrects a month's dividend; it wins over the collector.
func (r *Repository) SaveManualDividend(ctx context.Context, fund Fund, userID int64, dividend Dividend) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO fund_dividends(fund_id, period, payout_date, gross_per_cert_e4, net_per_cert_e4, source, updated_by)
		VALUES (?, ?, ?, ?, nullif(?, 0), 'manual', ?)
		ON CONFLICT (fund_id, period) DO UPDATE SET gross_per_cert_e4 = excluded.gross_per_cert_e4,
			net_per_cert_e4 = excluded.net_per_cert_e4, source = 'manual', updated_by = excluded.updated_by,
			updated_at = strftime('%Y-%m-%dT%H:%M:%fZ','now')`,
		fund.ID, dividend.Period, PayoutDate(dividend.Period, fund.DividendDay),
		dividend.GrossPerCertificate, dividend.NetPerCertificate, userID)
	return err
}

// HasDividend reports whether the month's dividend is known.
func (r *Repository) HasDividend(ctx context.Context, fundID int64, period string) (bool, error) {
	var found bool
	err := r.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM fund_dividends WHERE fund_id = ? AND period = ?)`, fundID, period).Scan(&found)
	return found, err
}

// EarliestDepositDate over all users: how far back the dividend history matters.
func (r *Repository) EarliestDepositDate(ctx context.Context, fundID int64) (string, error) {
	var date sql.NullString
	err := r.db.QueryRowContext(ctx, `SELECT min(deposit_date) FROM fund_deposits WHERE fund_id = ?`, fundID).Scan(&date)
	return date.String, err
}

// --- fetch runs ---

// FetchStatus is the outcome of one collector run.
type FetchStatus string

const (
	FetchOK         FetchStatus = "ok"
	FetchNoChange   FetchStatus = "no_change"
	FetchParseError FetchStatus = "parse_error"
	FetchHTTPError  FetchStatus = "http_error"
	FetchSuspicious FetchStatus = "suspicious" // a price jump waiting for confirmation
)

// FetchKind is what a run collected.
type FetchKind string

const (
	FetchPrice    FetchKind = "price"
	FetchDividend FetchKind = "dividend"
)

// FetchRun is one entry of the collector log.
type FetchRun struct {
	ID         int64
	FundID     int64
	Kind       FetchKind
	StartedAt  time.Time
	FinishedAt time.Time
	Status     FetchStatus
	Message    string
	Suspicious SitePrice // the price a suspicious run found
}

func (r *Repository) RecordRun(ctx context.Context, run FetchRun) error {
	var nav, buyPrice any
	if run.Status == FetchSuspicious {
		nav, buyPrice = run.Suspicious.NAV, run.Suspicious.BuyPrice
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO fetch_runs(fund_id, kind, started_at, finished_at, status, message, nav_e4, buy_price_e4)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		run.FundID, run.Kind, timestamp(run.StartedAt), timestamp(run.FinishedAt), run.Status, truncate(run.Message, 2000), nav, buyPrice)
	return err
}

// LastRun is the newest run of a kind.
func (r *Repository) LastRun(ctx context.Context, fundID int64, kind FetchKind) (FetchRun, error) {
	var run FetchRun
	var startedAt, finishedAt string
	var nav, buyPrice sql.NullInt64
	err := r.db.QueryRowContext(ctx, `SELECT id, fund_id, kind, started_at, finished_at, status, message, nav_e4, buy_price_e4
		FROM fetch_runs WHERE fund_id = ? AND kind = ? ORDER BY id DESC LIMIT 1`, fundID, kind).
		Scan(&run.ID, &run.FundID, &run.Kind, &startedAt, &finishedAt, &run.Status, &run.Message, &nav, &buyPrice)
	if errors.Is(err, sql.ErrNoRows) {
		return run, ErrNotFound
	}
	run.StartedAt, _ = time.Parse(timestampLayout, startedAt)
	run.FinishedAt, _ = time.Parse(timestampLayout, finishedAt)
	run.Suspicious = SitePrice{NAV: money.PriceE4(nav.Int64), BuyPrice: money.PriceE4(buyPrice.Int64)}
	return run, err
}

const timestampLayout = "2006-01-02T15:04:05.000Z"

func timestamp(t time.Time) string { return t.UTC().Format(timestampLayout) }

func rowsChanged(result sql.Result, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	rows, err := result.RowsAffected()
	return rows > 0, err
}

// truncate cuts to at most n bytes without breaking a UTF-8 character.
func truncate(text string, n int) string {
	if len(text) <= n {
		return text
	}
	for n > 0 && text[n]&0xC0 == 0x80 {
		n--
	}
	return text[:n]
}
