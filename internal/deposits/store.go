package deposits

import (
	"context"
	"database/sql"
	"errors"
)

// Viewer is who is looking: personal deposits are visible to their owner only,
// shared ones to every member of the owner's group (same rule as bond lots).
type Viewer struct {
	UserID  int64
	GroupID int64 // 0 = no group
}

var (
	ErrNotFound = errors.New("not found")
	ErrNoGroup  = errors.New("ви не в групі — спільні активи недоступні")
)

const visible = `((d.group_id IS NULL AND d.owner_id = ?) OR (d.group_id IS NOT NULL AND d.group_id = ?))`

const columns = `d.id, d.owner_id, u.username, coalesce(d.group_id, 0), d.bank, d.name, d.rate_bp, d.open_date, d.end_date,
	d.interest_mode, d.tax_bp, d.levy_bp, coalesce(d.auto_amount, 0), coalesce(d.auto_day, 0), coalesce(d.auto_from, ''),
	coalesce(d.closed_at, ''), coalesce(d.close_amount, 0), d.note`

const from = ` FROM deposits d JOIN users u ON u.id = d.owner_id `

func scan(sc interface{ Scan(...any) error }) (Deposit, error) {
	var d Deposit
	err := sc.Scan(&d.ID, &d.OwnerID, &d.OwnerName, &d.GroupID, &d.Bank, &d.Name, &d.RateBP, &d.OpenDate, &d.EndDate,
		&d.Mode, &d.TaxBP, &d.LevyBP, &d.AutoAmount, &d.AutoDay, &d.AutoFrom, &d.ClosedAt, &d.CloseAmount, &d.Note)
	return d, err
}

// List returns the deposits of one view ("personal" | "shared") with operations.
func List(ctx context.Context, db *sql.DB, v Viewer, shared bool) ([]Deposit, error) {
	where, arg := `d.group_id IS NULL AND d.owner_id = ?`, v.UserID
	if shared {
		if v.GroupID == 0 {
			return nil, nil
		}
		where, arg = `d.group_id = ?`, v.GroupID
	}
	rows, err := db.QueryContext(ctx, `SELECT `+columns+from+`WHERE `+where+` ORDER BY d.end_date, d.id`, arg) //nolint:gosec // where is one of two constants
	if err != nil {
		return nil, err
	}
	var ds []Deposit
	for rows.Next() {
		d, err := scan(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		ds = append(ds, d)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	for i := range ds {
		if ds[i].Ops, err = ops(ctx, db, ds[i].ID); err != nil {
			return nil, err
		}
	}
	return ds, nil
}

// Get returns one deposit if the viewer may see it.
func Get(ctx context.Context, db *sql.DB, v Viewer, id int64) (Deposit, error) {
	d, err := scan(db.QueryRowContext(ctx, `SELECT `+columns+from+`WHERE d.id = ? AND `+visible, id, v.UserID, v.GroupID))
	if errors.Is(err, sql.ErrNoRows) {
		return d, ErrNotFound
	}
	if err != nil {
		return d, err
	}
	d.Ops, err = ops(ctx, db, id)
	return d, err
}

func ops(ctx context.Context, db *sql.DB, id int64) ([]Op, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, op_date, amount FROM deposit_operations WHERE deposit_id = ? ORDER BY op_date, id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // read-only
	var out []Op
	for rows.Next() {
		var o Op
		if err := rows.Scan(&o.ID, &o.Date, &o.Amount); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// Input is what the user enters when opening a deposit.
type Input struct {
	Bank       string
	Name       string
	RateBP     int64
	OpenDate   string
	EndDate    string
	Mode       Mode
	TaxBP      int64
	LevyBP     int64
	Amount     int64 // opening amount
	AutoAmount int64 // 0 = no automatic top-up
	AutoDay    int
	AutoFrom   string
	Shared     bool
	Note       string
}

func nullable[T comparable](v T) any {
	var zero T
	if v == zero {
		return nil
	}
	return v
}

// Create inserts the deposit and its opening top-up in one transaction.
func Create(ctx context.Context, db *sql.DB, v Viewer, in Input) (int64, error) {
	var group any
	if in.Shared {
		if v.GroupID == 0 {
			return 0, ErrNoGroup
		}
		group = v.GroupID
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit
	var id int64
	err = tx.QueryRowContext(ctx, `INSERT INTO deposits
		(owner_id, group_id, bank, name, rate_bp, open_date, end_date, interest_mode, tax_bp, levy_bp, auto_amount, auto_day, auto_from, note)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		v.UserID, group, in.Bank, in.Name, in.RateBP, in.OpenDate, in.EndDate, in.Mode, in.TaxBP, in.LevyBP,
		nullable(in.AutoAmount), nullable(in.AutoDay), nullable(in.AutoFrom), in.Note).Scan(&id)
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO deposit_operations(deposit_id, op_date, amount) VALUES (?, ?, ?)`,
		id, in.OpenDate, in.Amount); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// Update edits a visible deposit. The opening operation (the earliest one)
// follows the new opening date and amount. Only the owner can make a shared
// deposit personal again (it would vanish from the editor's view otherwise).
func Update(ctx context.Context, db *sql.DB, v Viewer, id int64, in Input) error {
	var group any
	if in.Shared {
		if v.GroupID == 0 {
			return ErrNoGroup
		}
		group = v.GroupID
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit
	res, err := tx.ExecContext(ctx, `UPDATE deposits AS d SET
		group_id = ?, bank = ?, name = ?, rate_bp = ?, open_date = ?, end_date = ?, interest_mode = ?, tax_bp = ?, levy_bp = ?,
		auto_amount = ?, auto_day = ?, auto_from = ?, note = ?, updated_at = strftime('%Y-%m-%dT%H:%M:%fZ','now')
		WHERE d.id = ? AND `+visible+` AND (? IS NOT NULL OR d.owner_id = ?)`,
		group, in.Bank, in.Name, in.RateBP, in.OpenDate, in.EndDate, in.Mode, in.TaxBP, in.LevyBP,
		nullable(in.AutoAmount), nullable(in.AutoDay), nullable(in.AutoFrom), in.Note,
		id, v.UserID, v.GroupID, group, v.UserID)
	if err := affected(res, err); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE deposit_operations SET op_date = ?, amount = ?
		WHERE id = (SELECT id FROM deposit_operations WHERE deposit_id = ? ORDER BY op_date, id LIMIT 1)`,
		in.OpenDate, in.Amount, id); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteOperation removes one manual operation of a visible deposit.
func DeleteOperation(ctx context.Context, db *sql.DB, v Viewer, id, opID int64) error {
	res, err := db.ExecContext(ctx, `DELETE FROM deposit_operations WHERE id = ? AND deposit_id =
		(SELECT d.id FROM deposits d WHERE d.id = ? AND `+visible+`)`, opID, id, v.UserID, v.GroupID)
	return affected(res, err)
}

// AddOperation records a manual top-up (amount > 0) or withdrawal (< 0).
func AddOperation(ctx context.Context, db *sql.DB, v Viewer, id int64, date string, amount int64) error {
	res, err := db.ExecContext(ctx, `INSERT INTO deposit_operations(deposit_id, op_date, amount)
		SELECT d.id, ?, ? FROM deposits d WHERE d.id = ? AND `+visible, date, amount, id, v.UserID, v.GroupID)
	return affected(res, err)
}

// Close marks a deposit closed early with the amount actually received.
func Close(ctx context.Context, db *sql.DB, v Viewer, id int64, date string, amount int64) error {
	res, err := db.ExecContext(ctx, `UPDATE deposits AS d SET closed_at = ?, close_amount = ?,
		updated_at = strftime('%Y-%m-%dT%H:%M:%fZ','now') WHERE d.id = ? AND `+visible, date, amount, id, v.UserID, v.GroupID)
	return affected(res, err)
}

func Delete(ctx context.Context, db *sql.DB, v Viewer, id int64) error {
	res, err := db.ExecContext(ctx, `DELETE FROM deposits AS d WHERE d.id = ? AND `+visible, id, v.UserID, v.GroupID)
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
