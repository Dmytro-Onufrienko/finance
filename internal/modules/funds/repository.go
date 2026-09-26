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
	rows, err := r.db.QueryContext(ctx, `SELECT p.price_date, p.buy_price_e4, p.nav_e4, p.source, coalesce(u.username, '')
		FROM fund_prices p LEFT JOIN users u ON u.id = p.updated_by WHERE p.fund_id = ? ORDER BY p.price_date`, fundID)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // read-only
	var prices []Price
	for rows.Next() {
		var p Price
		if err := rows.Scan(&p.Date, &p.BuyPrice, &p.NAV, &p.Source, &p.UpdatedBy); err != nil {
			return nil, err
		}
		prices = append(prices, p)
	}
	return prices, rows.Err()
}

// PriceOn is the price of exactly that day.
func (r *Repository) PriceOn(ctx context.Context, fundID int64, date string) (Price, error) {
	var p Price
	err := r.db.QueryRowContext(ctx, `SELECT price_date, buy_price_e4, nav_e4, source FROM fund_prices
		WHERE fund_id = ? AND price_date = ?`, fundID, date).Scan(&p.Date, &p.BuyPrice, &p.NAV, &p.Source)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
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
	rows, err := r.db.QueryContext(ctx, `SELECT d.period, d.payout_date, d.gross_per_cert_e4, coalesce(d.net_per_cert_e4, 0),
		d.source, d.source_url, coalesce(u.username, '')
		FROM fund_dividends d LEFT JOIN users u ON u.id = d.updated_by WHERE d.fund_id = ? ORDER BY d.period`, fundID)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // read-only
	var dividends []Dividend
	for rows.Next() {
		var d Dividend
		if err := rows.Scan(&d.Period, &d.PayoutDate, &d.GrossPerCertificate, &d.NetPerCertificate, &d.Source, &d.SourceURL, &d.UpdatedBy); err != nil {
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

// --- a user's holding: deposits, settings, reconciliations ---
//
// Each user sees and changes only their own rows: every query below has
// owner_id = ? (user_id for settings).

// Deposits of the user in the fund, oldest first.
func (r *Repository) Deposits(ctx context.Context, ownerID, fundID int64) ([]Deposit, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, deposit_date, amount, price_e4, price_source, note FROM fund_deposits
		WHERE owner_id = ? AND fund_id = ? ORDER BY deposit_date, id`, ownerID, fundID)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // read-only
	var deposits []Deposit
	for rows.Next() {
		var d Deposit
		if err := rows.Scan(&d.ID, &d.Date, &d.Amount, &d.Price, &d.PriceSource, &d.Note); err != nil {
			return nil, err
		}
		deposits = append(deposits, d)
	}
	return deposits, rows.Err()
}

func (r *Repository) GetDeposit(ctx context.Context, ownerID, fundID, id int64) (Deposit, error) {
	var d Deposit
	err := r.db.QueryRowContext(ctx, `SELECT id, deposit_date, amount, price_e4, price_source, note FROM fund_deposits
		WHERE id = ? AND owner_id = ? AND fund_id = ?`, id, ownerID, fundID).
		Scan(&d.ID, &d.Date, &d.Amount, &d.Price, &d.PriceSource, &d.Note)
	if errors.Is(err, sql.ErrNoRows) {
		return d, ErrNotFound
	}
	return d, err
}

func (r *Repository) CreateDeposit(ctx context.Context, ownerID, fundID int64, deposit Deposit) (int64, error) {
	result, err := r.db.ExecContext(ctx, `INSERT INTO fund_deposits(owner_id, fund_id, deposit_date, amount, price_e4, price_source, note)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, ownerID, fundID, deposit.Date, deposit.Amount, deposit.Price, deposit.PriceSource, deposit.Note)
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

func (r *Repository) UpdateDeposit(ctx context.Context, ownerID, fundID int64, deposit Deposit) error {
	result, err := r.db.ExecContext(ctx, `UPDATE fund_deposits SET deposit_date = ?, amount = ?, price_e4 = ?, price_source = ?, note = ?,
		updated_at = strftime('%Y-%m-%dT%H:%M:%fZ','now') WHERE id = ? AND owner_id = ? AND fund_id = ?`,
		deposit.Date, deposit.Amount, deposit.Price, deposit.PriceSource, deposit.Note, deposit.ID, ownerID, fundID)
	return requireChanged(result, err)
}

func (r *Repository) DeleteDeposit(ctx context.Context, ownerID, fundID, id int64) error {
	result, err := r.db.ExecContext(ctx, `DELETE FROM fund_deposits WHERE id = ? AND owner_id = ? AND fund_id = ?`, id, ownerID, fundID)
	return requireChanged(result, err)
}

// Settings of the user for the fund; defaults when never saved.
func (r *Repository) Settings(ctx context.Context, userID, fundID int64) (Settings, error) {
	var settings Settings
	err := r.db.QueryRowContext(ctx, `SELECT auto_reinvest FROM user_fund_settings WHERE user_id = ? AND fund_id = ?`, userID, fundID).
		Scan(&settings.AutoReinvest)
	if errors.Is(err, sql.ErrNoRows) {
		return settings, nil
	}
	return settings, err
}

func (r *Repository) SaveSettings(ctx context.Context, userID, fundID int64, settings Settings) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO user_fund_settings(user_id, fund_id, auto_reinvest) VALUES (?, ?, ?)
		ON CONFLICT (user_id, fund_id) DO UPDATE SET auto_reinvest = excluded.auto_reinvest,
			updated_at = strftime('%Y-%m-%dT%H:%M:%fZ','now')`, userID, fundID, settings.AutoReinvest)
	return err
}

// Reconciliations of the user in the fund, oldest first.
func (r *Repository) Reconciliations(ctx context.Context, ownerID, fundID int64) ([]Reconciliation, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, reconciled_on, certificates, coalesce(cash, 0), cash IS NOT NULL, note
		FROM fund_reconciliations WHERE owner_id = ? AND fund_id = ? ORDER BY reconciled_on, id`, ownerID, fundID)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // read-only
	var reconciliations []Reconciliation
	for rows.Next() {
		var rc Reconciliation
		if err := rows.Scan(&rc.ID, &rc.Date, &rc.Certificates, &rc.Cash, &rc.HasCash, &rc.Note); err != nil {
			return nil, err
		}
		reconciliations = append(reconciliations, rc)
	}
	return reconciliations, rows.Err()
}

func (r *Repository) CreateReconciliation(ctx context.Context, ownerID, fundID int64, reconciliation Reconciliation) error {
	var cash any
	if reconciliation.HasCash {
		cash = reconciliation.Cash
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO fund_reconciliations(owner_id, fund_id, reconciled_on, certificates, cash, note)
		VALUES (?, ?, ?, ?, ?, ?)`, ownerID, fundID, reconciliation.Date, reconciliation.Certificates, cash, reconciliation.Note)
	return err
}

func (r *Repository) DeleteReconciliation(ctx context.Context, ownerID, fundID, id int64) error {
	result, err := r.db.ExecContext(ctx, `DELETE FROM fund_reconciliations WHERE id = ? AND owner_id = ? AND fund_id = ?`, id, ownerID, fundID)
	return requireChanged(result, err)
}

// Holding loads everything the engine needs for one user.
func (r *Repository) Holding(ctx context.Context, userID int64, fund Fund, prices []Price, dividends []Dividend) (Holding, error) {
	holding := Holding{Fund: fund, Prices: prices, Dividends: dividends}
	var err error
	if holding.Deposits, err = r.Deposits(ctx, userID, fund.ID); err != nil {
		return holding, err
	}
	if holding.Reconciliations, err = r.Reconciliations(ctx, userID, fund.ID); err != nil {
		return holding, err
	}
	holding.Settings, err = r.Settings(ctx, userID, fund.ID)
	return holding, err
}

// GroupMembers are the users of a group, the viewer's included.
func (r *Repository) GroupMembers(ctx context.Context, groupID int64) ([]Member, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, username FROM users WHERE group_id = ? ORDER BY id`, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // read-only
	var members []Member
	for rows.Next() {
		var m Member
		if err := rows.Scan(&m.ID, &m.Username); err != nil {
			return nil, err
		}
		members = append(members, m)
	}
	return members, rows.Err()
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

// requireChanged turns "no row matched" (missing or someone else's) into ErrNotFound.
func requireChanged(result sql.Result, err error) error {
	changed, err := rowsChanged(result, err)
	if err == nil && !changed {
		return ErrNotFound
	}
	return err
}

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
