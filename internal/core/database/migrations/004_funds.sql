-- Investment funds (Inzhur). A fund is a row with its settings, not code:
-- another Inzhur fund = one more INSERT. Money in kopecks; certificate prices
-- and dividends per certificate in 1/10000 ₴ (*_e4: 11,5866 ₴ → 115866).
-- Nothing derived (certificates held, value, profit) is stored.
CREATE TABLE funds (
	id                  INTEGER PRIMARY KEY,
	code                TEXT NOT NULL UNIQUE,
	name                TEXT NOT NULL,
	provider            TEXT NOT NULL,
	has_dividends       INTEGER NOT NULL CHECK (has_dividends IN (0, 1)),
	dividend_day        INTEGER NOT NULL DEFAULT 10 CHECK (dividend_day BETWEEN 1 AND 28), -- paid on this day of the next month
	dividend_tax_bp     INTEGER NOT NULL DEFAULT 1400 CHECK (dividend_tax_bp BETWEEN 0 AND 10000), -- 9% ПДФО + 5% ВЗ
	price_source_url    TEXT NOT NULL,
	dividend_source_url TEXT NOT NULL DEFAULT '',
	active              INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0, 1))
) STRICT;

INSERT INTO funds(code, name, provider, has_dividends, dividend_day, dividend_tax_bp, price_source_url, dividend_source_url)
VALUES ('inzhur_reit', 'Inzhur REIT', 'Інжур', 1, 10, 1400,
	'https://www.inzhur.reit/offer/inzhur-reit', 'https://t.me/s/InzhurREIT');

-- Certificate prices per day, shared by all users. A manual price wins:
-- the collector never overwrites it.
CREATE TABLE fund_prices (
	fund_id      INTEGER NOT NULL REFERENCES funds(id),
	price_date   TEXT NOT NULL,                                    -- 'YYYY-MM-DD'
	buy_price_e4 INTEGER NOT NULL CHECK (buy_price_e4 > 0),        -- what a purchase costs
	nav_e4       INTEGER NOT NULL CHECK (nav_e4 > 0),              -- ВЧА: valuation and reinvest price
	source       TEXT NOT NULL CHECK (source IN ('auto', 'manual')),
	updated_by   INTEGER REFERENCES users(id),                     -- who entered or confirmed it
	raw_snippet  TEXT NOT NULL DEFAULT '',                         -- what the parser saw, for debugging
	fetched_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
	PRIMARY KEY (fund_id, price_date)
) STRICT;

-- Dividend per certificate for a month, shared by all users.
CREATE TABLE fund_dividends (
	fund_id           INTEGER NOT NULL REFERENCES funds(id),
	period            TEXT NOT NULL,                               -- 'YYYY-MM': the month it is for
	payout_date       TEXT NOT NULL,                               -- dividend_day of the next month, or the next weekday
	gross_per_cert_e4 INTEGER NOT NULL CHECK (gross_per_cert_e4 > 0),
	net_per_cert_e4   INTEGER CHECK (net_per_cert_e4 > 0),         -- as published; NULL = not published
	source            TEXT NOT NULL CHECK (source IN ('auto', 'manual')),
	source_url        TEXT NOT NULL DEFAULT '',                    -- the Telegram post
	updated_by        INTEGER REFERENCES users(id),
	created_at        TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
	updated_at        TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
	PRIMARY KEY (fund_id, period)
) STRICT;

-- The only thing a user enters: money spent on certificates on a date, at
-- the price of that date (kept in the row for good).
CREATE TABLE fund_deposits (
	id           INTEGER PRIMARY KEY,
	owner_id     INTEGER NOT NULL REFERENCES users(id),
	fund_id      INTEGER NOT NULL REFERENCES funds(id),
	deposit_date TEXT NOT NULL,
	amount       INTEGER NOT NULL CHECK (amount > 0),
	price_e4     INTEGER NOT NULL CHECK (price_e4 > 0),
	price_source TEXT NOT NULL CHECK (price_source IN ('auto', 'manual')),
	note         TEXT NOT NULL DEFAULT '',
	created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
	updated_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
) STRICT;

CREATE INDEX fund_deposits_owner ON fund_deposits(owner_id, fund_id, deposit_date);

-- Per-user settings of a fund. No row = defaults (no auto-reinvest).
CREATE TABLE user_fund_settings (
	user_id       INTEGER NOT NULL REFERENCES users(id),
	fund_id       INTEGER NOT NULL REFERENCES funds(id),
	auto_reinvest INTEGER NOT NULL CHECK (auto_reinvest IN (0, 1)),
	updated_at    TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
	PRIMARY KEY (user_id, fund_id)
) STRICT;

-- Optional check against the Inzhur cabinet: from this date the calculation
-- continues from the actual numbers.
CREATE TABLE fund_reconciliations (
	id               INTEGER PRIMARY KEY,
	owner_id         INTEGER NOT NULL REFERENCES users(id),
	fund_id          INTEGER NOT NULL REFERENCES funds(id),
	reconciled_on    TEXT NOT NULL,
	certificates     INTEGER NOT NULL CHECK (certificates >= 0),
	cash             INTEGER CHECK (cash >= 0),                     -- NULL = not checked
	note             TEXT NOT NULL DEFAULT '',
	created_at       TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
) STRICT;

CREATE INDEX fund_reconciliations_owner ON fund_reconciliations(owner_id, fund_id, reconciled_on);

-- Log of the price and dividend collectors.
CREATE TABLE fetch_runs (
	id           INTEGER PRIMARY KEY,
	fund_id      INTEGER NOT NULL REFERENCES funds(id),
	kind         TEXT NOT NULL CHECK (kind IN ('price', 'dividend')),
	started_at   TEXT NOT NULL,
	finished_at  TEXT NOT NULL,
	status       TEXT NOT NULL CHECK (status IN ('ok', 'no_change', 'parse_error', 'http_error', 'suspicious')),
	message      TEXT NOT NULL DEFAULT '',
	nav_e4       INTEGER,                                           -- a suspicious price waiting for confirmation
	buy_price_e4 INTEGER
) STRICT;

CREATE INDEX fetch_runs_recent ON fetch_runs(fund_id, kind, id);
