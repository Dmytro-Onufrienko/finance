package bonds

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// NBUURL lists all government bonds in the NBU depository with full payment
// schedules (open data, no auth).
const NBUURL = "https://bank.gov.ua/depo_securities?json"

type nbuSecurity struct {
	ISIN     string      `json:"cpcode"`
	Nominal  json.Number `json:"nominal"`
	Rate     json.Number `json:"auk_proc"`
	Maturity string      `json:"pgs_date"`
	Issue    string      `json:"razm_date"`
	Kind     string      `json:"cpdescr"`
	Period   int         `json:"pay_period"`
	Currency string      `json:"val_code"`
	Payments []struct {
		Date  string      `json:"pay_date"`
		Type  string      `json:"pay_type"` // "1" coupon, "2" redemption
		Value json.Number `json:"pay_val"`
	} `json:"payments"`
}

// FetchNBU downloads the NBU list and returns UAH bonds only.
func FetchNBU(ctx context.Context, url string) ([]Bond, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close() //nolint:errcheck // read-only
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("nbu: %s", resp.Status)
	}
	return ParseNBU(io.LimitReader(resp.Body, 50<<20))
}

// ParseNBU decodes the NBU JSON; money and rates are parsed as exact decimals.
func ParseNBU(r io.Reader) ([]Bond, error) {
	dec := json.NewDecoder(r)
	dec.UseNumber()
	var raw []nbuSecurity
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Errorf("nbu: decode: %w", err)
	}
	var out []Bond
	for _, s := range raw {
		if s.Currency != "UAH" {
			continue
		}
		b, err := s.toBond()
		if err != nil {
			return nil, fmt.Errorf("nbu: %s: %w", s.ISIN, err)
		}
		out = append(out, b)
	}
	return out, nil
}

func (s nbuSecurity) toBond() (Bond, error) {
	nominal, err := hundredths(s.Nominal)
	if err != nil {
		return Bond{}, err
	}
	rate, err := hundredths(s.Rate)
	if err != nil {
		return Bond{}, err
	}
	b := Bond{
		ISIN: s.ISIN, Nominal: nominal, RateBP: rate, Kind: s.Kind,
		IssueDate: s.Issue, MaturityDate: s.Maturity, PayPeriodDays: s.Period,
	}
	for _, p := range s.Payments {
		amount, err := hundredths(p.Value)
		if err != nil {
			return Bond{}, err
		}
		typ := map[string]string{"1": TypeCoupon, "2": TypeRedemption}[p.Type]
		if typ == "" {
			continue // unknown payment kind: ignore rather than miscount
		}
		b.Payments = append(b.Payments, Payment{Date: p.Date, Type: typ, Amount: amount})
	}
	slices.SortFunc(b.Payments, func(a, b Payment) int { return strings.Compare(a.Date+a.Type, b.Date+b.Type) })
	return b, nil
}

// hundredths parses a decimal like "62.5" into 6250 exactly (kopecks, basis points).
func hundredths(n json.Number) (int64, error) {
	s := n.String()
	whole, frac, _ := strings.Cut(s, ".")
	if len(frac) > 2 {
		if strings.Trim(frac[2:], "0") != "" {
			return 0, fmt.Errorf("more than 2 decimals: %s", s)
		}
		frac = frac[:2]
	}
	frac += strings.Repeat("0", 2-len(frac))
	v, err := strconv.ParseInt(whole+frac, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("bad number %q", s)
	}
	return v, nil
}

// SyncBonds upserts bonds and their schedules. Rows are touched only when
// something changed, so a daily sync doesn't defeat the "skip unchanged
// backup" check. Returns how many bonds were inserted or updated.
func SyncBonds(ctx context.Context, db *sql.DB, bonds []Bond, now time.Time) (int, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit
	ts := now.UTC().Format("2006-01-02T15:04:05.000Z")
	changed := 0
	for _, b := range bonds {
		var id int64
		err := tx.QueryRowContext(ctx, `
			INSERT INTO bonds(isin, nominal, rate_bp, kind, issue_date, maturity_date, pay_period_days, synced_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(isin) DO UPDATE SET
				nominal = excluded.nominal, rate_bp = excluded.rate_bp, kind = excluded.kind,
				issue_date = excluded.issue_date, maturity_date = excluded.maturity_date,
				pay_period_days = excluded.pay_period_days, synced_at = excluded.synced_at
			WHERE (nominal, rate_bp, kind, issue_date, maturity_date, pay_period_days)
				IS NOT (excluded.nominal, excluded.rate_bp, excluded.kind, excluded.issue_date, excluded.maturity_date, excluded.pay_period_days)
			RETURNING id`,
			b.ISIN, b.Nominal, b.RateBP, b.Kind, b.IssueDate, b.MaturityDate, b.PayPeriodDays, ts).Scan(&id)
		rowChanged := err == nil
		if errors.Is(err, sql.ErrNoRows) { // unchanged: DO UPDATE ... WHERE skipped the row
			err = tx.QueryRowContext(ctx, `SELECT id FROM bonds WHERE isin = ?`, b.ISIN).Scan(&id)
		}
		if err != nil {
			return 0, fmt.Errorf("upsert %s: %w", b.ISIN, err)
		}
		cur, err := loadPayments(ctx, tx, id)
		if err != nil {
			return 0, err
		}
		if !slices.Equal(cur, b.Payments) {
			rowChanged = true
			if _, err := tx.ExecContext(ctx, `DELETE FROM bond_payments WHERE bond_id = ?`, id); err != nil {
				return 0, err
			}
			for _, p := range b.Payments {
				if _, err := tx.ExecContext(ctx, `INSERT INTO bond_payments(bond_id, pay_date, type, amount) VALUES (?, ?, ?, ?)`,
					id, p.Date, p.Type, p.Amount); err != nil {
					return 0, fmt.Errorf("payment %s %s: %w", b.ISIN, p.Date, err)
				}
			}
		}
		if rowChanged {
			changed++
		}
	}
	return changed, tx.Commit()
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func loadPayments(ctx context.Context, q querier, bondID int64) ([]Payment, error) {
	rows, err := q.QueryContext(ctx, `SELECT pay_date, type, amount FROM bond_payments WHERE bond_id = ? ORDER BY pay_date, type`, bondID)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // read-only
	var ps []Payment
	for rows.Next() {
		var p Payment
		if err := rows.Scan(&p.Date, &p.Type, &p.Amount); err != nil {
			return nil, err
		}
		ps = append(ps, p)
	}
	return ps, rows.Err()
}
