package bonds

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// Viewer is who is looking: personal lots are visible to their owner only,
// shared lots to every member of the owner's group.
type Viewer struct {
	UserID  int64
	GroupID int64 // 0 = no group → no shared view
}

type Scope string

const (
	ScopePersonal Scope = "personal"
	ScopeShared   Scope = "shared"
)

var ErrNotFound = errors.New("not found")

// visible is the single visibility rule for reads and writes (args: user, group).
const visible = `((l.group_id IS NULL AND l.owner_id = ?) OR (l.group_id IS NOT NULL AND l.group_id = ?))`

const lotColumns = `l.id, l.owner_id, u.username, coalesce(l.group_id, 0), l.bank, l.quantity, l.price, l.fee,
	l.purchase_date, l.funding, coalesce(l.sold_at, ''), coalesce(l.sale_amount, 0), l.note,
	b.id, b.isin, b.nominal, b.rate_bp, b.kind, b.issue_date, b.maturity_date, b.pay_period_days`

const lotFrom = ` FROM bond_lots l JOIN bonds b ON b.id = l.bond_id JOIN users u ON u.id = l.owner_id `

func scanLot(sc interface{ Scan(...any) error }) (Lot, error) {
	var l Lot
	b := &l.Bond
	err := sc.Scan(&l.ID, &l.OwnerID, &l.OwnerName, &l.GroupID, &l.Bank, &l.Quantity, &l.Price, &l.Fee,
		&l.PurchaseDate, &l.Funding, &l.SoldAt, &l.SaleAmount, &l.Note,
		&b.ID, &b.ISIN, &b.Nominal, &b.RateBP, &b.Kind, &b.IssueDate, &b.MaturityDate, &b.PayPeriodDays)
	return l, err
}

// ListLots returns the lots of one view, with bond schedules loaded.
func ListLots(ctx context.Context, db *sql.DB, v Viewer, scope Scope) ([]Lot, error) {
	where := `l.group_id IS NULL AND l.owner_id = ?`
	arg := v.UserID
	if scope == ScopeShared {
		if v.GroupID == 0 {
			return nil, nil
		}
		where, arg = `l.group_id = ?`, v.GroupID
	}
	rows, err := db.QueryContext(ctx, `SELECT `+lotColumns+lotFrom+`WHERE `+where+` ORDER BY b.maturity_date, l.purchase_date, l.id`, arg)
	if err != nil {
		return nil, err
	}
	var lots []Lot
	for rows.Next() {
		l, err := scanLot(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		lots = append(lots, l)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	return lots, attachPayments(ctx, db, lots)
}

// GetLot returns one lot if the viewer may see it.
func GetLot(ctx context.Context, db *sql.DB, v Viewer, id int64) (Lot, error) {
	l, err := scanLot(db.QueryRowContext(ctx, `SELECT `+lotColumns+lotFrom+`WHERE l.id = ? AND `+visible, id, v.UserID, v.GroupID))
	if errors.Is(err, sql.ErrNoRows) {
		return l, ErrNotFound
	}
	if err != nil {
		return l, err
	}
	ls := []Lot{l}
	err = attachPayments(ctx, db, ls)
	return ls[0], err
}

func attachPayments(ctx context.Context, db *sql.DB, lots []Lot) error {
	cache := map[int64][]Payment{}
	for i := range lots {
		id := lots[i].Bond.ID
		ps, ok := cache[id]
		if !ok {
			var err error
			if ps, err = loadPayments(ctx, db, id); err != nil {
				return err
			}
			cache[id] = ps
		}
		lots[i].Bond.Payments = ps
	}
	return nil
}

// LotInput is what the user enters. Shared puts the lot into the viewer's group.
type LotInput struct {
	ISIN         string
	Bank         string
	Quantity     int64
	Price        int64
	Fee          int64
	PurchaseDate string
	Funding      string
	Shared       bool
	SoldAt       string
	SaleAmount   int64
	Note         string
}

var ErrNoGroup = errors.New("ви не в групі — спільні активи недоступні")

func (in LotInput) group(v Viewer) (any, error) {
	if !in.Shared {
		return nil, nil
	}
	if v.GroupID == 0 {
		return nil, ErrNoGroup
	}
	return v.GroupID, nil
}

func (in LotInput) sale() (any, any) {
	if in.SoldAt == "" {
		return nil, nil
	}
	return in.SoldAt, in.SaleAmount
}

func bondID(ctx context.Context, db *sql.DB, isin string) (int64, error) {
	var id int64
	err := db.QueryRowContext(ctx, `SELECT id FROM bonds WHERE isin = ?`, isin).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("ОВДП %s не знайдено в переліку НБУ", isin)
	}
	return id, err
}

func CreateLot(ctx context.Context, db *sql.DB, v Viewer, in LotInput) (int64, error) {
	group, err := in.group(v)
	if err != nil {
		return 0, err
	}
	bid, err := bondID(ctx, db, in.ISIN)
	if err != nil {
		return 0, err
	}
	soldAt, sale := in.sale()
	res, err := db.ExecContext(ctx, `INSERT INTO bond_lots
		(owner_id, group_id, bond_id, bank, quantity, price, fee, purchase_date, funding, sold_at, sale_amount, note)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		v.UserID, group, bid, in.Bank, in.Quantity, in.Price, in.Fee, in.PurchaseDate, in.Funding, soldAt, sale, in.Note)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateLot edits a visible lot (any group member may edit a shared one).
// The owner stays the original buyer; only the owner can make a shared lot
// personal again (otherwise it would vanish from the editor's view).
func UpdateLot(ctx context.Context, db *sql.DB, v Viewer, id int64, in LotInput) error {
	group, err := in.group(v)
	if err != nil {
		return err
	}
	bid, err := bondID(ctx, db, in.ISIN)
	if err != nil {
		return err
	}
	soldAt, sale := in.sale()
	res, err := db.ExecContext(ctx, `UPDATE bond_lots AS l SET
		group_id = ?, bond_id = ?, bank = ?, quantity = ?, price = ?, fee = ?, purchase_date = ?, funding = ?,
		sold_at = ?, sale_amount = ?, note = ?, updated_at = strftime('%Y-%m-%dT%H:%M:%fZ','now')
		WHERE l.id = ? AND `+visible+` AND (? IS NOT NULL OR l.owner_id = ?)`,
		group, bid, in.Bank, in.Quantity, in.Price, in.Fee, in.PurchaseDate, in.Funding, soldAt, sale, in.Note,
		id, v.UserID, v.GroupID, group, v.UserID)
	return affected(res, err)
}

func DeleteLot(ctx context.Context, db *sql.DB, v Viewer, id int64) error {
	res, err := db.ExecContext(ctx, `DELETE FROM bond_lots AS l WHERE l.id = ? AND `+visible, id, v.UserID, v.GroupID)
	return affected(res, err)
}

func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return errors.Join(err, ErrNotFound)
	}
	return nil
}

// ListBonds returns bonds maturing after `from` (for the purchase form), with
// the next coupon after `from` so the form can show the real coupon rate.
func ListBonds(ctx context.Context, db *sql.DB, from string) ([]Bond, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, isin, nominal, rate_bp, kind, issue_date, maturity_date, pay_period_days,
		coalesce((SELECT amount FROM bond_payments p WHERE p.bond_id = b.id AND p.type = 'coupon' AND p.pay_date > ?1
			ORDER BY p.pay_date LIMIT 1), 0)
		FROM bonds b WHERE maturity_date > ?1 ORDER BY maturity_date, isin`, from)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // read-only
	var bs []Bond
	for rows.Next() {
		var b Bond
		if err := rows.Scan(&b.ID, &b.ISIN, &b.Nominal, &b.RateBP, &b.Kind, &b.IssueDate, &b.MaturityDate, &b.PayPeriodDays, &b.NextCoupon); err != nil {
			return nil, err
		}
		bs = append(bs, b)
	}
	return bs, rows.Err()
}

// GetBond looks a bond up by ISIN (without its schedule).
func GetBond(ctx context.Context, db *sql.DB, isin string) (Bond, error) {
	var b Bond
	err := db.QueryRowContext(ctx, `SELECT id, isin, nominal, rate_bp, kind, issue_date, maturity_date, pay_period_days
		FROM bonds WHERE isin = ?`, isin).Scan(&b.ID, &b.ISIN, &b.Nominal, &b.RateBP, &b.Kind, &b.IssueDate, &b.MaturityDate, &b.PayPeriodDays)
	if errors.Is(err, sql.ErrNoRows) {
		return b, ErrNotFound
	}
	return b, err
}
