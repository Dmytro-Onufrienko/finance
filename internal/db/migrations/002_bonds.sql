-- Groups: users in one group see each other's shared assets.
CREATE TABLE groups (
	id         INTEGER PRIMARY KEY,
	name       TEXT NOT NULL,
	created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
) STRICT;

ALTER TABLE users ADD COLUMN group_id INTEGER REFERENCES groups(id);

-- Existing users (the two of us) start in one shared group.
INSERT INTO groups(name) SELECT 'Зоопарк' WHERE EXISTS (SELECT 1 FROM users);
UPDATE users SET group_id = (SELECT min(id) FROM groups) WHERE group_id IS NULL;

-- A government bond (ОВДП), synced from the NBU depository list by ISIN.
-- Calendar dates are 'YYYY-MM-DD'; money is kopecks.
CREATE TABLE bonds (
	id              INTEGER PRIMARY KEY,
	isin            TEXT NOT NULL UNIQUE,
	nominal         INTEGER NOT NULL,          -- kopecks paid back per bond at maturity
	rate_bp         INTEGER NOT NULL,          -- NBU auk_proc in basis points; display only
	kind            TEXT NOT NULL DEFAULT '',  -- NBU cpdescr: Середньострокові, Довгострокові інфляційні, …
	issue_date      TEXT NOT NULL DEFAULT '',
	maturity_date   TEXT NOT NULL,
	pay_period_days INTEGER NOT NULL DEFAULT 0,
	synced_at       TEXT NOT NULL
) STRICT;

-- Payment schedule per ONE bond. The source of truth for all calculations:
-- coupons differ from the nominal rate for many bonds.
CREATE TABLE bond_payments (
	bond_id  INTEGER NOT NULL REFERENCES bonds(id) ON DELETE CASCADE,
	pay_date TEXT NOT NULL,
	type     TEXT NOT NULL CHECK (type IN ('coupon', 'redemption')),
	amount   INTEGER NOT NULL,                 -- kopecks per bond
	PRIMARY KEY (bond_id, pay_date, type)
) STRICT, WITHOUT ROWID;

-- One purchase = one asset (e.g. 9 bonds bought together).
-- group_id NULL = personal (owner only); set = shared with that group.
-- Status is derived: sold (sold_at set) | paid (maturity passed) | active.
CREATE TABLE bond_lots (
	id            INTEGER PRIMARY KEY,
	owner_id      INTEGER NOT NULL REFERENCES users(id),
	group_id      INTEGER REFERENCES groups(id),
	bond_id       INTEGER NOT NULL REFERENCES bonds(id),
	bank          TEXT NOT NULL,
	quantity      INTEGER NOT NULL CHECK (quantity > 0),
	price         INTEGER NOT NULL CHECK (price > 0),       -- kopecks paid per bond (incl. accrued coupon)
	fee           INTEGER NOT NULL DEFAULT 0 CHECK (fee >= 0),
	purchase_date TEXT NOT NULL,
	funding       TEXT NOT NULL CHECK (funding IN ('savings', 'payouts')),
	sold_at       TEXT,
	sale_amount   INTEGER CHECK (sale_amount >= 0),         -- kopecks received for the whole lot
	note          TEXT NOT NULL DEFAULT '',
	created_at    TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
	updated_at    TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
	CHECK ((sold_at IS NULL) = (sale_amount IS NULL))
) STRICT;

CREATE INDEX bond_lots_owner ON bond_lots(owner_id) WHERE group_id IS NULL;
CREATE INDEX bond_lots_group ON bond_lots(group_id) WHERE group_id IS NOT NULL;
