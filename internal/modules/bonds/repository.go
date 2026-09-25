package bonds

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"finance/internal/modules/common/access"
)

var ErrNotFound = errors.New("not found")

// Repository is the SQL for bonds and purchases (tables bonds, bond_payments, bond_lots).
type Repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) *Repository { return &Repository{db: db} }

// --- bonds (NBU list) -------------------------------------------------------

// SyncBonds upserts bonds and their schedules. Rows are written only when
// something changed in the NBU data, so a daily sync doesn't defeat the
// "skip unchanged backup" check. Returns how many bonds were added or changed.
func (r *Repository) SyncBonds(ctx context.Context, bonds []Bond, now time.Time) (int, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit
	syncedAt := now.UTC().Format("2006-01-02T15:04:05.000Z")
	changedCount := 0
	for _, bond := range bonds {
		var bondID int64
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
			bond.ISIN, bond.Nominal, bond.AuctionRate, bond.Kind, bond.IssueDate, bond.MaturityDate, bond.CouponPeriodDays, syncedAt).Scan(&bondID)
		bondChanged := err == nil
		if errors.Is(err, sql.ErrNoRows) { // unchanged: the WHERE above skipped the update
			err = tx.QueryRowContext(ctx, `SELECT id FROM bonds WHERE isin = ?`, bond.ISIN).Scan(&bondID)
		}
		if err != nil {
			return 0, fmt.Errorf("upsert %s: %w", bond.ISIN, err)
		}
		storedPayments, err := loadPayments(ctx, tx, bondID)
		if err != nil {
			return 0, err
		}
		if !slices.Equal(storedPayments, bond.Payments) {
			bondChanged = true
			if err := replacePayments(ctx, tx, bondID, bond.Payments); err != nil {
				return 0, fmt.Errorf("payments of %s: %w", bond.ISIN, err)
			}
		}
		if bondChanged {
			changedCount++
		}
	}
	return changedCount, tx.Commit()
}

func replacePayments(ctx context.Context, tx *sql.Tx, bondID int64, payments []Payment) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM bond_payments WHERE bond_id = ?`, bondID); err != nil {
		return err
	}
	for _, payment := range payments {
		if _, err := tx.ExecContext(ctx, `INSERT INTO bond_payments(bond_id, pay_date, type, amount) VALUES (?, ?, ?, ?)`,
			bondID, payment.Date, payment.Kind, payment.AmountPerBond); err != nil {
			return err
		}
	}
	return nil
}

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func loadPayments(ctx context.Context, db queryer, bondID int64) ([]Payment, error) {
	rows, err := db.QueryContext(ctx, `SELECT pay_date, type, amount FROM bond_payments WHERE bond_id = ? ORDER BY pay_date, type`, bondID)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // read-only
	var payments []Payment
	for rows.Next() {
		var payment Payment
		if err := rows.Scan(&payment.Date, &payment.Kind, &payment.AmountPerBond); err != nil {
			return nil, err
		}
		payments = append(payments, payment)
	}
	return payments, rows.Err()
}

// ListBondsOnSale returns bonds maturing after the date, each with its next
// coupon (enough to show the real coupon rate in the purchase form).
func (r *Repository) ListBondsOnSale(ctx context.Context, after string) ([]Bond, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, isin, nominal, rate_bp, kind, issue_date, maturity_date, pay_period_days,
			coalesce((SELECT amount FROM bond_payments p WHERE p.bond_id = b.id AND p.type = 'coupon' AND p.pay_date > ?1
				ORDER BY p.pay_date LIMIT 1), 0)
		FROM bonds b WHERE maturity_date > ?1 ORDER BY maturity_date, isin`, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // read-only
	var bonds []Bond
	for rows.Next() {
		var bond Bond
		if err := rows.Scan(&bond.ID, &bond.ISIN, &bond.Nominal, &bond.AuctionRate, &bond.Kind, &bond.IssueDate,
			&bond.MaturityDate, &bond.CouponPeriodDays, &bond.NextCouponAmount); err != nil {
			return nil, err
		}
		bonds = append(bonds, bond)
	}
	return bonds, rows.Err()
}

// FindBondByISIN returns a bond without its schedule.
func (r *Repository) FindBondByISIN(ctx context.Context, isin string) (Bond, error) {
	var bond Bond
	err := r.db.QueryRowContext(ctx, `SELECT id, isin, nominal, rate_bp, kind, issue_date, maturity_date, pay_period_days
		FROM bonds WHERE isin = ?`, isin).Scan(&bond.ID, &bond.ISIN, &bond.Nominal, &bond.AuctionRate, &bond.Kind,
		&bond.IssueDate, &bond.MaturityDate, &bond.CouponPeriodDays)
	if errors.Is(err, sql.ErrNoRows) {
		return bond, ErrNotFound
	}
	return bond, err
}

// --- purchases ----------------------------------------------------------------

const purchaseColumns = `l.id, l.owner_id, u.username, coalesce(l.group_id, 0), l.bank, l.quantity, l.price, l.fee,
	l.purchase_date, l.funding, coalesce(l.sold_at, ''), coalesce(l.sale_amount, 0), l.note,
	b.id, b.isin, b.nominal, b.rate_bp, b.kind, b.issue_date, b.maturity_date, b.pay_period_days`

const purchaseJoins = ` FROM bond_lots l JOIN bonds b ON b.id = l.bond_id JOIN users u ON u.id = l.owner_id `

func scanPurchase(row interface{ Scan(...any) error }) (Purchase, error) {
	var purchase Purchase
	bond := &purchase.Bond
	err := row.Scan(&purchase.ID, &purchase.OwnerID, &purchase.OwnerName, &purchase.GroupID, &purchase.Bank,
		&purchase.Quantity, &purchase.PricePerBond, &purchase.Fee, &purchase.PurchaseDate, &purchase.Funding,
		&purchase.SoldAt, &purchase.SaleAmount, &purchase.Note,
		&bond.ID, &bond.ISIN, &bond.Nominal, &bond.AuctionRate, &bond.Kind, &bond.IssueDate, &bond.MaturityDate, &bond.CouponPeriodDays)
	return purchase, err
}

// ListPurchases returns the purchases of one scope with their bond schedules.
func (r *Repository) ListPurchases(ctx context.Context, viewer access.Viewer, scope access.Scope) ([]Purchase, error) {
	inScope, args := viewer.InScopeSQL("l", scope)
	rows, err := r.db.QueryContext(ctx, `SELECT `+purchaseColumns+purchaseJoins+
		`WHERE `+inScope+` ORDER BY b.maturity_date, l.purchase_date, l.id`, args...)
	if err != nil {
		return nil, err
	}
	var purchases []Purchase
	for rows.Next() {
		purchase, err := scanPurchase(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		purchases = append(purchases, purchase)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	return purchases, r.attachSchedules(ctx, purchases)
}

// GetPurchase returns one purchase if the viewer may see it.
func (r *Repository) GetPurchase(ctx context.Context, viewer access.Viewer, id int64) (Purchase, error) {
	canSee, args := viewer.CanSeeSQL("l")
	purchase, err := scanPurchase(r.db.QueryRowContext(ctx, `SELECT `+purchaseColumns+purchaseJoins+
		`WHERE l.id = ? AND `+canSee, append([]any{id}, args...)...))
	if errors.Is(err, sql.ErrNoRows) {
		return purchase, ErrNotFound
	}
	if err != nil {
		return purchase, err
	}
	purchases := []Purchase{purchase}
	err = r.attachSchedules(ctx, purchases)
	return purchases[0], err
}

// attachSchedules loads each bond's payments once, however many purchases share it.
func (r *Repository) attachSchedules(ctx context.Context, purchases []Purchase) error {
	scheduleByBond := map[int64][]Payment{}
	for i := range purchases {
		bondID := purchases[i].Bond.ID
		schedule, loaded := scheduleByBond[bondID]
		if !loaded {
			var err error
			if schedule, err = loadPayments(ctx, r.db, bondID); err != nil {
				return err
			}
			scheduleByBond[bondID] = schedule
		}
		purchases[i].Bond.Payments = schedule
	}
	return nil
}

func (r *Repository) CreatePurchase(ctx context.Context, viewer access.Viewer, input PurchaseInput) (int64, error) {
	groupID, err := viewer.GroupIDFor(input.Shared)
	if err != nil {
		return 0, err
	}
	bond, err := r.FindBondByISIN(ctx, input.ISIN)
	if err != nil {
		return 0, err
	}
	soldAt, saleAmount := saleColumns(input)
	result, err := r.db.ExecContext(ctx, `INSERT INTO bond_lots
		(owner_id, group_id, bond_id, bank, quantity, price, fee, purchase_date, funding, sold_at, sale_amount, note)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		viewer.UserID, groupID, bond.ID, input.Bank, input.Quantity, input.PricePerBond, input.Fee, input.PurchaseDate,
		input.Funding, soldAt, saleAmount, input.Note)
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

// UpdatePurchase edits a visible purchase; the owner stays the original buyer.
func (r *Repository) UpdatePurchase(ctx context.Context, viewer access.Viewer, id int64, input PurchaseInput) error {
	groupID, err := viewer.GroupIDFor(input.Shared)
	if err != nil {
		return err
	}
	bond, err := r.FindBondByISIN(ctx, input.ISIN)
	if err != nil {
		return err
	}
	soldAt, saleAmount := saleColumns(input)
	canSee, canSeeArgs := viewer.CanSeeSQL("l")
	ownerOnly, ownerArgs := viewer.OwnerOnlyIfPersonalSQL("l", groupID)
	args := []any{
		groupID, bond.ID, input.Bank, input.Quantity, input.PricePerBond, input.Fee, input.PurchaseDate,
		input.Funding, soldAt, saleAmount, input.Note, id,
	}
	args = append(append(args, canSeeArgs...), ownerArgs...)
	result, err := r.db.ExecContext(ctx, `UPDATE bond_lots AS l SET
		group_id = ?, bond_id = ?, bank = ?, quantity = ?, price = ?, fee = ?, purchase_date = ?, funding = ?,
		sold_at = ?, sale_amount = ?, note = ?, updated_at = strftime('%Y-%m-%dT%H:%M:%fZ','now')
		WHERE l.id = ? AND `+canSee+` AND `+ownerOnly, args...)
	return requireAffected(result, err)
}

func (r *Repository) DeletePurchase(ctx context.Context, viewer access.Viewer, id int64) error {
	canSee, args := viewer.CanSeeSQL("l")
	result, err := r.db.ExecContext(ctx, `DELETE FROM bond_lots AS l WHERE l.id = ? AND `+canSee, append([]any{id}, args...)...)
	return requireAffected(result, err)
}

// saleColumns: both NULL for a purchase that isn't sold.
func saleColumns(input PurchaseInput) (soldAt, saleAmount any) {
	if input.SoldAt == "" {
		return nil, nil
	}
	return input.SoldAt, input.SaleAmount
}

// requireAffected turns "no row matched" (missing or not visible) into ErrNotFound.
func requireAffected(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	if rows, err := result.RowsAffected(); err != nil || rows == 0 {
		return errors.Join(err, ErrNotFound)
	}
	return nil
}
