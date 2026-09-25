package bonds

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"finance/internal/core/database"
	"finance/internal/modules/common/access"
)

// Three users: alice and bob share a group, carol has none.
var (
	alice = access.Viewer{UserID: 1, GroupID: 1}
	bob   = access.Viewer{UserID: 2, GroupID: 1}
	carol = access.Viewer{UserID: 3}
)

func newTestRepository(t *testing.T) *Repository {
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
	mustExec(t, db, `INSERT INTO groups(id, name) VALUES (1, 'g')`)
	mustExec(t, db, `INSERT INTO users(id, username, password_hash, group_id) VALUES (1,'alice','x',1), (2,'bob','x',1), (3,'carol','x',NULL)`)
	repository := NewRepository(db)
	if _, err := repository.SyncBonds(ctx, readTestBonds(t), time.Now()); err != nil {
		t.Fatal(err)
	}
	return repository
}

func mustExec(t *testing.T, db *sql.DB, query string) {
	t.Helper()
	if _, err := db.Exec(query); err != nil {
		t.Fatal(err)
	}
}

func TestSyncWritesOnlyChanges(t *testing.T) {
	repository := newTestRepository(t)
	bonds := readTestBonds(t)
	changed, err := repository.SyncBonds(context.Background(), bonds, time.Now())
	if err != nil || changed != 0 {
		t.Fatalf("second sync changed %d bonds, %v — must be 0 (keeps backups deduplicated)", changed, err)
	}
	bonds[0].Payments[0].AmountPerBond++ // the NBU changed a coupon
	if changed, _ := repository.SyncBonds(context.Background(), bonds, time.Now()); changed != 1 {
		t.Fatalf("changed schedule: %d updates, want 1", changed)
	}
}

func TestPurchaseVisibility(t *testing.T) {
	ctx := context.Background()
	repository := newTestRepository(t)
	input := PurchaseInput{ISIN: "UA4000236624", Bank: "Sens Bank", Quantity: 9, PricePerBond: 109000, PurchaseDate: "2026-05-01", Funding: FundingNewSavings}

	personalID, err := repository.CreatePurchase(ctx, alice, input)
	if err != nil {
		t.Fatal(err)
	}
	input.Shared = true
	sharedID, err := repository.CreatePurchase(ctx, alice, input)
	if err != nil {
		t.Fatal(err)
	}

	count := func(viewer access.Viewer, scope access.Scope) int {
		purchases, err := repository.ListPurchases(ctx, viewer, scope)
		if err != nil {
			t.Fatal(err)
		}
		return len(purchases)
	}
	if count(alice, access.ScopePersonal) != 1 || count(alice, access.ScopeShared) != 1 {
		t.Fatal("the owner must see 1 personal + 1 shared")
	}
	if count(bob, access.ScopePersonal) != 0 || count(bob, access.ScopeShared) != 1 {
		t.Fatal("a group member must see only the shared purchase")
	}
	if count(carol, access.ScopeShared) != 0 {
		t.Fatal("a user without a group must not see shared purchases")
	}
	if _, err := repository.GetPurchase(ctx, bob, personalID); !errors.Is(err, ErrNotFound) {
		t.Fatal("a group member read someone's personal purchase")
	}
	if err := repository.DeletePurchase(ctx, bob, personalID); !errors.Is(err, ErrNotFound) {
		t.Fatal("a group member deleted someone's personal purchase")
	}

	// a member edits the shared purchase; the owner stays alice
	input.Quantity = 10
	if err := repository.UpdatePurchase(ctx, bob, sharedID, input); err != nil {
		t.Fatal(err)
	}
	purchase, err := repository.GetPurchase(ctx, alice, sharedID)
	if err != nil || purchase.Quantity != 10 || purchase.OwnerID != alice.UserID || len(purchase.Bond.Payments) == 0 {
		t.Fatalf("%+v %v", purchase, err)
	}
	// only the owner can make it personal again
	input.Shared = false
	if err := repository.UpdatePurchase(ctx, bob, sharedID, input); !errors.Is(err, ErrNotFound) {
		t.Fatal("a non-owner made a shared purchase personal")
	}
	if err := repository.UpdatePurchase(ctx, alice, sharedID, input); err != nil {
		t.Fatal(err)
	}
	if count(bob, access.ScopeShared) != 0 || count(alice, access.ScopePersonal) != 2 {
		t.Fatal("making it personal did not move the purchase")
	}

	input.Shared = true
	if _, err := repository.CreatePurchase(ctx, carol, input); !errors.Is(err, access.ErrNoGroup) {
		t.Fatalf("want ErrNoGroup, got %v", err)
	}

	// a sold purchase round-trips
	input.Shared, input.SoldAt, input.SaleAmount = false, "2026-09-01", 950000
	if err := repository.UpdatePurchase(ctx, alice, personalID, input); err != nil {
		t.Fatal(err)
	}
	if purchase, _ := repository.GetPurchase(ctx, alice, personalID); CalculatePurchase(purchase, "2026-09-23").Status != StatusSold {
		t.Fatal("purchase not sold")
	}
}

func TestBondsOnSaleShowTheNextCoupon(t *testing.T) {
	ctx := context.Background()
	repository := newTestRepository(t)
	bonds, err := repository.ListBondsOnSale(ctx, "2026-01-01")
	if err != nil || len(bonds) != 2 {
		t.Fatalf("%d bonds, %v", len(bonds), err)
	}
	// sorted by maturity; UA4000236624 (2026): coupon 81.75, half-yearly → 16.35%
	if bonds[0].ISIN != "UA4000236624" || bonds[0].NextCouponRate() != 1635 {
		t.Fatalf("%s rate %d", bonds[0].ISIN, bonds[0].NextCouponRate())
	}
	if _, err := repository.FindBondByISIN(ctx, "UA0000000000"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}
