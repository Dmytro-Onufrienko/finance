-- Bank deposits. Visibility like bond_lots: group_id NULL = personal.
-- Money in kopecks, rates in basis points, calendar dates 'YYYY-MM-DD'.
CREATE TABLE deposits (
	id              INTEGER PRIMARY KEY,
	owner_id        INTEGER NOT NULL REFERENCES users(id),
	group_id        INTEGER REFERENCES groups(id),
	bank            TEXT NOT NULL,
	name            TEXT NOT NULL DEFAULT '',                -- e.g. contract number
	rate_bp         INTEGER NOT NULL CHECK (rate_bp > 0),
	open_date       TEXT NOT NULL,
	end_date        TEXT NOT NULL,
	interest_mode   TEXT NOT NULL CHECK (interest_mode IN ('payout', 'capitalize', 'end')),
	tax_bp          INTEGER NOT NULL DEFAULT 1800,           -- ПДФО
	levy_bp         INTEGER NOT NULL DEFAULT 500,            -- військовий збір
	auto_amount     INTEGER CHECK (auto_amount > 0),         -- automatic monthly top-up
	auto_day        INTEGER CHECK (auto_day BETWEEN 1 AND 31),
	auto_from       TEXT,
	closed_at       TEXT,                                    -- early closing
	close_amount    INTEGER CHECK (close_amount >= 0),       -- received on closing, total
	note            TEXT NOT NULL DEFAULT '',
	created_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
	updated_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
	CHECK (end_date > open_date),
	CHECK ((auto_amount IS NULL) = (auto_day IS NULL) AND (auto_amount IS NULL) = (auto_from IS NULL)),
	CHECK ((closed_at IS NULL) = (close_amount IS NULL))
) STRICT;

CREATE INDEX deposits_owner ON deposits(owner_id) WHERE group_id IS NULL;
CREATE INDEX deposits_group ON deposits(group_id) WHERE group_id IS NOT NULL;

-- Manual top-ups (amount > 0) and withdrawals (amount < 0). Opening = first top-up.
CREATE TABLE deposit_operations (
	id         INTEGER PRIMARY KEY,
	deposit_id INTEGER NOT NULL REFERENCES deposits(id) ON DELETE CASCADE,
	op_date    TEXT NOT NULL,
	amount     INTEGER NOT NULL CHECK (amount <> 0),
	created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
) STRICT;

CREATE INDEX deposit_operations_deposit ON deposit_operations(deposit_id, op_date);
