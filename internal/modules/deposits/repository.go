package deposits

import (
	"context"
	"database/sql"
	"errors"

	"finance/internal/modules/common/access"
	"finance/internal/modules/common/money"
)

var ErrNotFound = errors.New("not found")

// Repository is the SQL for deposits and their operations
// (tables deposits, deposit_operations).
type Repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) *Repository { return &Repository{db: db} }

const depositColumns = `d.id, d.owner_id, u.username, coalesce(d.group_id, 0), d.bank, d.name, d.rate_bp, d.open_date, d.end_date,
	d.interest_mode, d.tax_bp, d.levy_bp, coalesce(d.auto_amount, 0), coalesce(d.auto_day, 0), coalesce(d.auto_from, ''),
	coalesce(d.closed_at, ''), coalesce(d.close_amount, 0), d.note`

const depositJoins = ` FROM deposits d JOIN users u ON u.id = d.owner_id `

func scanDeposit(row interface{ Scan(...any) error }) (Deposit, error) {
	var d Deposit
	err := row.Scan(&d.ID, &d.OwnerID, &d.OwnerName, &d.GroupID, &d.Bank, &d.Name, &d.Rate, &d.OpenDate, &d.EndDate,
		&d.InterestMode, &d.IncomeTaxRate, &d.MilitaryLevyRate, &d.AutoTopUpAmount, &d.AutoTopUpDay, &d.AutoTopUpFrom,
		&d.ClosedEarlyOn, &d.ClosedAmount, &d.Note)
	return d, err
}

// List returns the deposits of one scope with their operations.
func (r *Repository) List(ctx context.Context, viewer access.Viewer, scope access.Scope) ([]Deposit, error) {
	inScope, args := viewer.InScopeSQL("d", scope)
	rows, err := r.db.QueryContext(ctx, `SELECT `+depositColumns+depositJoins+`WHERE `+inScope+` ORDER BY d.end_date, d.id`, args...) //nolint:gosec // conditions are built from constants
	if err != nil {
		return nil, err
	}
	var deposits []Deposit
	for rows.Next() {
		deposit, err := scanDeposit(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		deposits = append(deposits, deposit)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	for i := range deposits {
		if deposits[i].Operations, err = r.listOperations(ctx, deposits[i].ID); err != nil {
			return nil, err
		}
	}
	return deposits, nil
}

// Get returns one deposit if the viewer may see it.
func (r *Repository) Get(ctx context.Context, viewer access.Viewer, id int64) (Deposit, error) {
	canSee, args := viewer.CanSeeSQL("d")
	deposit, err := scanDeposit(r.db.QueryRowContext(ctx, `SELECT `+depositColumns+depositJoins+`WHERE d.id = ? AND `+canSee, append([]any{id}, args...)...))
	if errors.Is(err, sql.ErrNoRows) {
		return deposit, ErrNotFound
	}
	if err != nil {
		return deposit, err
	}
	deposit.Operations, err = r.listOperations(ctx, id)
	return deposit, err
}

func (r *Repository) listOperations(ctx context.Context, depositID int64) ([]Operation, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, op_date, amount FROM deposit_operations WHERE deposit_id = ? ORDER BY op_date, id`, depositID)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // read-only
	var operations []Operation
	for rows.Next() {
		var operation Operation
		if err := rows.Scan(&operation.ID, &operation.Date, &operation.Amount); err != nil {
			return nil, err
		}
		operations = append(operations, operation)
	}
	return operations, rows.Err()
}

// autoTopUpColumns: all three NULL when there is no automatic top-up.
func autoTopUpColumns(input DepositInput) (amount, day, from any) {
	if input.AutoTopUpAmount == 0 {
		return nil, nil, nil
	}
	return input.AutoTopUpAmount, input.AutoTopUpDay, input.AutoTopUpFrom
}

// Create inserts the deposit and its opening top-up in one transaction.
func (r *Repository) Create(ctx context.Context, viewer access.Viewer, input DepositInput) (int64, error) {
	groupID, err := viewer.GroupIDFor(input.Shared)
	if err != nil {
		return 0, err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit
	autoAmount, autoDay, autoFrom := autoTopUpColumns(input)
	var id int64
	err = tx.QueryRowContext(ctx, `INSERT INTO deposits
		(owner_id, group_id, bank, name, rate_bp, open_date, end_date, interest_mode, tax_bp, levy_bp, auto_amount, auto_day, auto_from, note)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		viewer.UserID, groupID, input.Bank, input.Name, input.Rate, input.OpenDate, input.EndDate, input.InterestMode,
		input.IncomeTaxRate, input.MilitaryLevyRate, autoAmount, autoDay, autoFrom, input.Note).Scan(&id)
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO deposit_operations(deposit_id, op_date, amount) VALUES (?, ?, ?)`,
		id, input.OpenDate, input.OpeningAmount); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// Update edits a visible deposit; the opening operation (the earliest one)
// follows the new opening date and amount.
func (r *Repository) Update(ctx context.Context, viewer access.Viewer, id int64, input DepositInput) error {
	groupID, err := viewer.GroupIDFor(input.Shared)
	if err != nil {
		return err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit
	autoAmount, autoDay, autoFrom := autoTopUpColumns(input)
	canSee, canSeeArgs := viewer.CanSeeSQL("d")
	ownerOnly, ownerArgs := viewer.OwnerOnlyIfPersonalSQL("d", groupID)
	args := []any{
		groupID, input.Bank, input.Name, input.Rate, input.OpenDate, input.EndDate, input.InterestMode,
		input.IncomeTaxRate, input.MilitaryLevyRate, autoAmount, autoDay, autoFrom, input.Note, id,
	}
	args = append(append(args, canSeeArgs...), ownerArgs...)
	result, err := tx.ExecContext(ctx, `UPDATE deposits AS d SET
		group_id = ?, bank = ?, name = ?, rate_bp = ?, open_date = ?, end_date = ?, interest_mode = ?, tax_bp = ?, levy_bp = ?,
		auto_amount = ?, auto_day = ?, auto_from = ?, note = ?, updated_at = strftime('%Y-%m-%dT%H:%M:%fZ','now')
		WHERE d.id = ? AND `+canSee+` AND `+ownerOnly, args...)
	if err := requireAffected(result, err); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE deposit_operations SET op_date = ?, amount = ?
		WHERE id = (SELECT id FROM deposit_operations WHERE deposit_id = ? ORDER BY op_date, id LIMIT 1)`,
		input.OpenDate, input.OpeningAmount, id); err != nil {
		return err
	}
	return tx.Commit()
}

// AddOperation records a top-up (amount > 0) or withdrawal (< 0).
func (r *Repository) AddOperation(ctx context.Context, viewer access.Viewer, depositID int64, date string, amount money.Kopecks) error {
	canSee, args := viewer.CanSeeSQL("d")
	result, err := r.db.ExecContext(ctx, `INSERT INTO deposit_operations(deposit_id, op_date, amount)
		SELECT d.id, ?, ? FROM deposits d WHERE d.id = ? AND `+canSee, append([]any{date, amount, depositID}, args...)...)
	return requireAffected(result, err)
}

// DeleteOperation removes one operation of a visible deposit.
func (r *Repository) DeleteOperation(ctx context.Context, viewer access.Viewer, depositID, operationID int64) error {
	canSee, args := viewer.CanSeeSQL("d")
	result, err := r.db.ExecContext(ctx, `DELETE FROM deposit_operations WHERE id = ? AND deposit_id =
		(SELECT d.id FROM deposits d WHERE d.id = ? AND `+canSee+`)`, append([]any{operationID, depositID}, args...)...)
	return requireAffected(result, err)
}

// CloseEarly marks a deposit closed before its end with the amount received.
func (r *Repository) CloseEarly(ctx context.Context, viewer access.Viewer, id int64, date string, amount money.Kopecks) error {
	canSee, args := viewer.CanSeeSQL("d")
	result, err := r.db.ExecContext(ctx, `UPDATE deposits AS d SET closed_at = ?, close_amount = ?,
		updated_at = strftime('%Y-%m-%dT%H:%M:%fZ','now') WHERE d.id = ? AND `+canSee, append([]any{date, amount, id}, args...)...)
	return requireAffected(result, err)
}

func (r *Repository) Delete(ctx context.Context, viewer access.Viewer, id int64) error {
	canSee, args := viewer.CanSeeSQL("d")
	result, err := r.db.ExecContext(ctx, `DELETE FROM deposits AS d WHERE d.id = ? AND `+canSee, append([]any{id}, args...)...)
	return requireAffected(result, err)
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
