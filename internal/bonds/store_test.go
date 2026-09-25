package bonds

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"finance/internal/core/database"
)

func TestHundredths(t *testing.T) {
	for in, want := range map[string]int64{"1000": 100000, "62.5": 6250, "81.75": 8175, "16.35": 1635, "0": 0, "4.170": 417} {
		if got, err := hundredths(json.Number(in)); err != nil || got != want {
			t.Errorf("%s → %d, %v; want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"1.234", "abc", "1e3"} {
		if _, err := hundredths(json.Number(bad)); err == nil {
			t.Errorf("%s: expected error", bad)
		}
	}
}

func TestParseNBU(t *testing.T) {
	f, err := os.Open("testdata/nbu.json")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	bs, err := ParseNBU(f)
	if err != nil {
		t.Fatal(err)
	}
	if len(bs) != 2 {
		t.Fatalf("want 2 UAH bonds (USD skipped), got %d", len(bs))
	}
	b := bs[0]
	if b.ISIN != "UA4000236624" || b.Nominal != 100000 || b.RateBP != 1635 || b.MaturityDate != "2026-10-14" {
		t.Fatalf("%+v", b)
	}
	last := b.Payments[len(b.Payments)-1]
	if last.Type != TypeRedemption || last.Amount != 100000 || b.Payments[0].Amount != 8175 {
		t.Fatalf("payments %+v", b.Payments)
	}
}

// fixture: DB with two users in one group + a third user without a group,
// bonds synced from testdata.
func fixture(t *testing.T) (*sql.DB, Viewer, Viewer, Viewer) {
	t.Helper()
	ctx := context.Background()
	d, err := database.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := database.Migrate(ctx, d); err != nil {
		t.Fatal(err)
	}
	mustExec(t, d, `INSERT INTO groups(id, name) VALUES (1, 'g')`)
	mustExec(t, d, `INSERT INTO users(id, username, password_hash, group_id) VALUES (1,'a','x',1), (2,'b','x',1), (3,'c','x',NULL)`)
	f, _ := os.Open("testdata/nbu.json")
	defer f.Close()
	bs, err := ParseNBU(f)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := SyncBonds(ctx, d, bs, time.Now()); err != nil {
		t.Fatal(err)
	}
	return d, Viewer{1, 1}, Viewer{2, 1}, Viewer{3, 0}
}

func mustExec(t *testing.T, d *sql.DB, q string) {
	t.Helper()
	if _, err := d.Exec(q); err != nil {
		t.Fatal(err)
	}
}

func TestSyncIsIdempotent(t *testing.T) {
	d, _, _, _ := fixture(t)
	f, _ := os.Open("testdata/nbu.json")
	defer f.Close()
	bs, _ := ParseNBU(f)
	n, err := SyncBonds(context.Background(), d, bs, time.Now())
	if err != nil || n != 0 {
		t.Fatalf("second sync changed %d bonds, %v — must be 0 (keeps backups deduplicated)", n, err)
	}
	bs[0].Payments[0].Amount++ // NBU changed a coupon
	if n, _ := SyncBonds(context.Background(), d, bs, time.Now()); n != 1 {
		t.Fatalf("changed schedule: %d updates, want 1", n)
	}
}

func TestLotVisibility(t *testing.T) {
	ctx := context.Background()
	d, a, b, c := fixture(t)
	in := LotInput{ISIN: "UA4000236624", Bank: "Sens", Quantity: 9, Price: 109000, PurchaseDate: "2026-05-01", Funding: FundingSavings}

	personal, err := CreateLot(ctx, d, a, in)
	if err != nil {
		t.Fatal(err)
	}
	in.Shared = true
	shared, err := CreateLot(ctx, d, a, in)
	if err != nil {
		t.Fatal(err)
	}

	count := func(v Viewer, s Scope) int {
		ls, err := ListLots(ctx, d, v, s)
		if err != nil {
			t.Fatal(err)
		}
		return len(ls)
	}
	if count(a, ScopePersonal) != 1 || count(a, ScopeShared) != 1 {
		t.Fatal("owner must see 1 personal + 1 shared")
	}
	if count(b, ScopePersonal) != 0 || count(b, ScopeShared) != 1 {
		t.Fatal("group member must see only the shared lot")
	}
	if count(c, ScopeShared) != 0 {
		t.Fatal("user without group must not see shared lots")
	}
	if _, err := GetLot(ctx, d, b, personal); !errors.Is(err, ErrNotFound) {
		t.Fatal("group member read someone's personal lot")
	}
	if err := DeleteLot(ctx, d, b, personal); !errors.Is(err, ErrNotFound) {
		t.Fatal("group member deleted someone's personal lot")
	}

	// member edits the shared lot; owner stays a
	in.Quantity = 10
	if err := UpdateLot(ctx, d, b, shared, in); err != nil {
		t.Fatal(err)
	}
	l, err := GetLot(ctx, d, a, shared)
	if err != nil || l.Quantity != 10 || l.OwnerID != 1 || len(l.Bond.Payments) == 0 {
		t.Fatalf("%+v %v", l, err)
	}
	// only the owner can make it personal again
	in.Shared = false
	if err := UpdateLot(ctx, d, b, shared, in); !errors.Is(err, ErrNotFound) {
		t.Fatal("non-owner made a shared lot personal")
	}
	if err := UpdateLot(ctx, d, a, shared, in); err != nil {
		t.Fatal(err)
	}
	if count(b, ScopeShared) != 0 || count(a, ScopePersonal) != 2 {
		t.Fatal("unshare did not move the lot")
	}

	// user without a group cannot share
	in.Shared = true
	if _, err := CreateLot(ctx, d, c, in); !errors.Is(err, ErrNoGroup) {
		t.Fatalf("want ErrNoGroup, got %v", err)
	}

	// sold lot round-trips
	in.Shared, in.SoldAt, in.SaleAmount = false, "2026-09-01", 950000
	if err := UpdateLot(ctx, d, a, personal, in); err != nil {
		t.Fatal(err)
	}
	if l, _ := GetLot(ctx, d, a, personal); Summarize(l, "2026-09-23").Status != StatusSold {
		t.Fatal("lot not sold")
	}
}

func TestListBondsNextCoupon(t *testing.T) {
	d, _, _, _ := fixture(t)
	bs, err := ListBonds(context.Background(), d, "2026-01-01")
	if err != nil || len(bs) != 2 {
		t.Fatalf("%d bonds, %v", len(bs), err)
	}
	// sorted by maturity; UA4000236624 (2026): coupon 81.75, half-yearly → 16.35%
	if bs[0].ISIN != "UA4000236624" || bs[0].NextCouponRateBP() != 1635 {
		t.Fatalf("%s rate %d", bs[0].ISIN, bs[0].NextCouponRateBP())
	}
	if _, err := GetBond(context.Background(), d, "UA0000000000"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}
