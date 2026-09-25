package deposits

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"finance/internal/core/database"
)

func fixture(t *testing.T) (*sql.DB, Viewer, Viewer, Viewer) {
	t.Helper()
	d, err := database.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := database.Migrate(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO groups(id, name) VALUES (1, 'g')`,
		`INSERT INTO users(id, username, password_hash, group_id) VALUES (1,'a','x',1), (2,'b','x',1), (3,'c','x',NULL)`,
	} {
		if _, err := d.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return d, Viewer{1, 1}, Viewer{2, 1}, Viewer{3, 0}
}

func TestStore(t *testing.T) {
	ctx := context.Background()
	d, a, b, c := fixture(t)
	in := Input{
		Bank: "monobank", RateBP: 1600, OpenDate: "2026-05-12", EndDate: "2028-05-12", Mode: ModePayout,
		TaxBP: 1800, LevyBP: 500, Amount: 100000, AutoAmount: 100000, AutoDay: 1, AutoFrom: "2026-07-01",
	}

	personal, err := Create(ctx, d, a, in)
	if err != nil {
		t.Fatal(err)
	}
	in.Shared = true
	shared, err := Create(ctx, d, a, in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Create(ctx, d, c, in); !errors.Is(err, ErrNoGroup) {
		t.Fatalf("no group: %v", err)
	}

	n := func(v Viewer, sh bool) int {
		ds, err := List(ctx, d, v, sh)
		if err != nil {
			t.Fatal(err)
		}
		return len(ds)
	}
	if n(a, false) != 1 || n(a, true) != 1 || n(b, false) != 0 || n(b, true) != 1 || n(c, true) != 0 {
		t.Fatal("visibility")
	}
	if err := AddOperation(ctx, d, b, personal, "2026-06-01", 5000); !errors.Is(err, ErrNotFound) {
		t.Fatal("group member added to someone's personal deposit")
	}
	if err := AddOperation(ctx, d, b, shared, "2026-06-01", 5000); err != nil {
		t.Fatal(err)
	}
	dep, err := Get(ctx, d, a, shared)
	if err != nil || len(dep.Ops) != 2 || dep.Ops[0].Amount != 100000 || dep.AutoDay != 1 || dep.OwnerName != "a" {
		t.Fatalf("%+v %v", dep, err)
	}
	if err := Close(ctx, d, b, shared, "2026-08-01", 250000); err != nil {
		t.Fatal(err)
	}
	dep, _ = Get(ctx, d, a, shared)
	if Summarize(dep, "2026-09-01").Status != StatusClosed {
		t.Fatal("not closed")
	}
	if err := Delete(ctx, d, b, personal); !errors.Is(err, ErrNotFound) {
		t.Fatal("group member deleted someone's personal deposit")
	}
	if err := Delete(ctx, d, a, personal); err != nil {
		t.Fatal(err)
	}
	var ops int
	d.QueryRow(`SELECT count(*) FROM deposit_operations WHERE deposit_id = ?`, personal).Scan(&ops)
	if ops != 0 {
		t.Fatal("operations must be deleted with the deposit")
	}
}

func TestUpdateAndDeleteOp(t *testing.T) {
	ctx := context.Background()
	d, a, b, _ := fixture(t)
	// created with wrong defaults (opened "today"), as happens in real life
	in := Input{Bank: "monobank", RateBP: 1600, OpenDate: "2026-09-24", EndDate: "2027-09-24", Mode: ModePayout, TaxBP: 1800, LevyBP: 500, Amount: 100000, Shared: true}
	id, err := Create(ctx, d, a, in)
	if err != nil {
		t.Fatal(err)
	}
	in.OpenDate, in.EndDate = "2026-05-12", "2028-05-12"
	if err := Update(ctx, d, b, id, in); err != nil { // group member may edit a shared deposit
		t.Fatal(err)
	}
	dep, _ := Get(ctx, d, a, id)
	if dep.OpenDate != "2026-05-12" || len(dep.Ops) != 1 || dep.Ops[0].Date != "2026-05-12" {
		t.Fatalf("opening op must follow the new opening date: %+v", dep)
	}
	in.Shared = false
	if err := Update(ctx, d, b, id, in); !errors.Is(err, ErrNotFound) {
		t.Fatal("non-owner made a shared deposit personal")
	}

	for _, date := range []string{"2026-05-25", "2026-05-29"} {
		if err := AddOperation(ctx, d, a, id, date, 5600); err != nil {
			t.Fatal(err)
		}
	}

	dep, _ = Get(ctx, d, a, id)
	if err := DeleteOperation(ctx, d, a, id, dep.Ops[1].ID); err != nil {
		t.Fatal(err)
	}
	if err := DeleteOperation(ctx, d, a, id+100, dep.Ops[2].ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("deleted an operation through a wrong deposit id")
	}
	dep, _ = Get(ctx, d, a, id)
	if len(dep.Ops) != 2 {
		t.Fatalf("ops left %d", len(dep.Ops))
	}
}
