-- updated_at stays NULL until the first real UPDATE
CREATE OR REPLACE FUNCTION set_updated_at () RETURNS trigger AS $$
BEGIN
  NEW.updated_at = now();
  RETURN NEW;
END
$$ LANGUAGE plpgsql;

-- The engine is a rule engine over parameters: named numbers it computes
-- for each side of a transaction, in the order their dependencies give.
-- Policy types say what their policies do (kind) and to which parameter;
-- a policy row says where it applies (scope, window, measure, is_enforced)
-- and its details hold the numbers, one per range (tier). Every policy is
-- returned as config (GET /v1/policies); the engine (reserve) evaluates
-- only rows with is_enforced, and does nothing with a policy measuring an
-- EXTERNAL parameter. COIN_MIN / COIN_MAX rows are config for the
-- accounting service (is_enforced false).

-- A parameter is a number the engine knows for a transaction:
--   INPUT     from the transaction: AMOUNT (its amount), COUNT (1)
--   POLICY    the sum of the lines of the CHARGE policies whose type adds
--             to it (0 when none applies)
--   EXPR      expression over other parameters: + - * / ( ) min max,
--             e.g. FEE - min(FEE_DISCOUNT, FEE)
--   EXTERNAL  known to another service only (BALANCE): never computed;
--             policies measuring it are config only
-- reported parameters are the side's charges in the response. A parameter's
-- code and source are fixed once created. The dependencies of all
-- parameters (expressions, and the ranges and bases of the policies adding
-- to them) never form a cycle; the application checks every write.
CREATE TABLE parameters (
  id bigserial PRIMARY KEY,
  code text NOT NULL UNIQUE,
  description text,
  source text NOT NULL,
  expression text, -- EXPR only
  reported boolean NOT NULL DEFAULT false,
  active boolean NOT NULL DEFAULT true,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz
);

INSERT INTO parameters (code, description, source, expression, reported) VALUES
  ('AMOUNT',       'The transaction amount',                          'INPUT',    NULL, false),
  ('COUNT',        'One per transaction',                             'INPUT',    NULL, false),
  ('BALANCE',      'Wallet balance; enforced by the accounting service', 'EXTERNAL', NULL, false),
  ('FEE',          'Fee charged',                                     'POLICY',   NULL, true),
  ('FEE_DISCOUNT', 'Discounts off the fee',                           'POLICY',   NULL, false),
  ('CASHBACK',     'Discounts off the amount',                        'POLICY',   NULL, false),
  ('DISCOUNT',     'Taken off what the side pays: fee discounts up to the fee, cashback up to the amount',
                                                                      'EXPR',     'min(FEE_DISCOUNT, FEE) + min(CASHBACK, AMOUNT)', true),
  ('NET_FEE',      'The fee minus the fee discounts',                 'EXPR',     'FEE - min(FEE_DISCOUNT, FEE)', false),
  ('TAX',          'Tax charged',                                     'POLICY',   NULL, true);

-- A policy type says what its policies do: kind picks the behaviour,
-- parameter what it acts on. Both are fixed once created: every policy of
-- the type relies on them. A new type needs no code change.
--   LIMIT   blocks a transaction whose measure breaks a bound (no parameter)
--   WAIVER  sets its parameter (POLICY) to 0 while every waiver of it has room
--   CHARGE  adds its policies' lines to its parameter (POLICY)
CREATE TABLE policy_types (
  id bigserial PRIMARY KEY,
  code text NOT NULL UNIQUE,
  description text,
  kind text NOT NULL,
  parameter_id bigint REFERENCES parameters (id) ON DELETE RESTRICT,
  active boolean NOT NULL DEFAULT true,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz
);

INSERT INTO policy_types (code, description, kind, parameter_id)
SELECT t.code, t.description, t.kind, p.id
FROM (VALUES
  ('COIN_MIN',           'Minimum balance a wallet must keep after a transaction', 'LIMIT',  NULL),
  ('COIN_MAX',           'Maximum balance a wallet may hold after a transaction',  'LIMIT',  NULL),
  ('TXN_MIN',            'Minimum of a single transaction',                        'LIMIT',  NULL),
  ('TXN_MAX',            'Maximum of a single transaction',                        'LIMIT',  NULL),
  ('TOTAL_MAX',          'Maximum total over a window',                            'LIMIT',  NULL),
  ('NO_FEE_TRANSACTION', 'First N transactions per window are free',               'WAIVER', 'FEE'),
  ('TXN_FEE',            'Fee per transaction',                                    'CHARGE', 'FEE'),
  ('TXN_DISCOUNT',       'Discount off the fee',                                   'CHARGE', 'FEE_DISCOUNT'),
  ('TXN_CASHBACK',       'Discount off the amount',                                'CHARGE', 'CASHBACK'),
  ('TXN_TAX',            'Tax per transaction',                                    'CHARGE', 'TAX')
) t (code, description, kind, parameter)
LEFT JOIN parameters p ON p.code = t.parameter;

CREATE TABLE policy_groups (
  id bigserial PRIMARY KEY,
  wallet_type text NOT NULL,
  currency varchar(3) NOT NULL, -- ISO 4217
  tier text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz,
  UNIQUE (wallet_type, currency, tier)
);

-- policies and custom_policies share one id space, so a policy id
-- recorded in usage_ledger never collides across the two tables.
CREATE SEQUENCE policy_id_seq;

-- A policy row is a rule of its type's kind: where it applies and what
-- picks its detail. Its details (policy_details) hold the numbers:
--   is_enforced           false: config only, the engine skips it
--   measure_parameter_id  LIMIT / WAIVER: what is measured and added to
--                         usage (COUNT adds 1); CHARGE: what a window cap
--                         counts, COUNT or the type's own parameter (the
--                         amount charged); none per TRANSACTION
--   range_parameter_id    what picks the detail (AMOUNT when not tiered)
-- window_type: TRANSACTION = this transaction alone, nothing accumulates; DAILY / MONTHLY
-- (UTC calendar); LIFETIME = accumulates and never resets.
-- policy_type_id / transaction_type / channel / direction / window_type /
-- measure_parameter_id are the identity and immutable: changing one
-- means a new row.
-- direction: ALL | OUT | IN
CREATE TABLE policies (
  id bigint PRIMARY KEY DEFAULT nextval('policy_id_seq'),
  policy_group_id bigint NOT NULL REFERENCES policy_groups (id) ON DELETE CASCADE,
  policy_type_id bigint NOT NULL REFERENCES policy_types (id) ON DELETE CASCADE,
  transaction_type text NOT NULL DEFAULT 'ALL',
  channel text NOT NULL DEFAULT 'ALL',
  direction text NOT NULL DEFAULT 'ALL',
  window_type text NOT NULL DEFAULT 'TRANSACTION',
  is_enforced boolean NOT NULL DEFAULT true,
  measure_parameter_id bigint REFERENCES parameters (id) ON DELETE RESTRICT,
  range_parameter_id bigint NOT NULL REFERENCES parameters (id) ON DELETE RESTRICT,
  effective_from timestamptz NOT NULL DEFAULT now(),
  effective_to timestamptz, -- NULL: effective with no end
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz
);

CREATE UNIQUE INDEX policies_identity_idx ON policies (
  policy_group_id,
  policy_type_id,
  transaction_type,
  channel,
  direction,
  window_type,
  measure_parameter_id
) NULLS NOT DISTINCT;

CREATE INDEX policies_group_page_idx ON policies (policy_group_id, id);

-- resolve: a group's policies effective now
CREATE INDEX policies_group_effective_idx ON policies (policy_group_id, effective_from, effective_to);

-- A policy's details, one per range of its range parameter: the
-- transaction takes the detail whose [range_from, range_to) holds the
-- range parameter, and is priced by that detail alone (no detail holds it:
-- the policy does not apply). A policy that is not tiered has one detail,
-- 0 to NULL. Ranges of one policy never overlap. Checked by the kind in
-- the application:
--   LIMIT   operator, value: usage over the window must satisfy it
--   WAIVER  value: free while usage before the transaction < value, for
--           every waiver of the parameter (the strictest wins)
--   CHARGE  value_type FLAT (value is the amount) or PERCENTAGE (value is a
--           percentage of base_parameter_id); optional cap: with
--           TRANSACTION the most one transaction is charged, with DAILY /
--           MONTHLY / LIFETIME the most charged per window, counted in the
--           policy's measure
-- range_from, value and cap are never negative: parameters say how they
-- combine.
-- operator: EQ | NEQ | GT | GTE | LT | LTE
CREATE TABLE policy_details (
  id bigserial PRIMARY KEY,
  policy_id bigint NOT NULL REFERENCES policies (id) ON DELETE CASCADE,
  range_from numeric(24, 4) NOT NULL DEFAULT 0, -- inclusive
  range_to numeric(24, 4), -- exclusive; NULL: no end
  value_type text, -- CHARGE only: FLAT | PERCENTAGE
  base_parameter_id bigint REFERENCES parameters (id) ON DELETE RESTRICT, -- PERCENTAGE only
  operator text, -- LIMIT only
  value numeric(24, 4) NOT NULL,
  cap numeric(24, 4), -- CHARGE only
  created_at timestamptz NOT NULL DEFAULT now()
);

-- one detail per range start; also reads a policy's details in order
CREATE UNIQUE INDEX policy_details_range_idx ON policy_details (policy_id, range_from);

CREATE TABLE custom_policies (
  id bigint PRIMARY KEY DEFAULT nextval('policy_id_seq'),
  wallet_id text NOT NULL,
  policy_type_id bigint NOT NULL REFERENCES policy_types (id) ON DELETE CASCADE,
  transaction_type text NOT NULL DEFAULT 'ALL',
  channel text NOT NULL DEFAULT 'ALL',
  direction text NOT NULL DEFAULT 'ALL',
  window_type text NOT NULL DEFAULT 'TRANSACTION',
  is_enforced boolean NOT NULL DEFAULT true,
  measure_parameter_id bigint REFERENCES parameters (id) ON DELETE RESTRICT,
  range_parameter_id bigint NOT NULL REFERENCES parameters (id) ON DELETE RESTRICT,
  effective_from timestamptz NOT NULL DEFAULT now(),
  effective_to timestamptz,
  reason text,
  created_by text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz
);

CREATE UNIQUE INDEX custom_policies_identity_idx ON custom_policies (
  wallet_id,
  policy_type_id,
  transaction_type,
  channel,
  direction,
  window_type,
  measure_parameter_id
) NULLS NOT DISTINCT;

CREATE INDEX custom_policies_wallet_page_idx ON custom_policies (wallet_id, id);

-- resolve: a wallet's custom policies effective now
CREATE INDEX custom_policies_wallet_effective_idx ON custom_policies (wallet_id, effective_from, effective_to);

CREATE INDEX custom_policies_expiry_idx ON custom_policies (effective_to)
WHERE
  effective_to IS NOT NULL;

-- a custom policy's details, as policy_details
CREATE TABLE custom_policy_details (
  id bigserial PRIMARY KEY,
  custom_policy_id bigint NOT NULL REFERENCES custom_policies (id) ON DELETE CASCADE,
  range_from numeric(24, 4) NOT NULL DEFAULT 0,
  range_to numeric(24, 4),
  value_type text,
  base_parameter_id bigint REFERENCES parameters (id) ON DELETE RESTRICT,
  operator text,
  value numeric(24, 4) NOT NULL,
  cap numeric(24, 4),
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX custom_policy_details_range_idx ON custom_policy_details (custom_policy_id, range_from);

-- ---------------------------------------------------------------------
-- read-only views per kind, for people: one row per detail, with only
-- the columns its kind uses and type and parameter codes. The service reads the tables.
-- ---------------------------------------------------------------------

-- LIMIT: the measure, over the window, must satisfy operator value.
CREATE VIEW limit_policies AS
SELECT
  p.id,
  d.id AS detail_id,
  p.policy_group_id,
  pt.code AS policy_type,
  p.transaction_type,
  p.channel,
  p.direction,
  p.window_type,
  m.code AS measure,
  r.code AS range_parameter,
  d.range_from,
  d.range_to,
  d.operator,
  d.value,
  p.is_enforced,
  p.effective_from,
  p.effective_to
FROM
  policies p
  JOIN policy_details d ON d.policy_id = p.id
  JOIN policy_types pt ON pt.id = p.policy_type_id
  JOIN parameters r ON r.id = p.range_parameter_id
  LEFT JOIN parameters m ON m.id = p.measure_parameter_id
WHERE
  pt.kind = 'LIMIT';

CREATE VIEW custom_limit_policies AS
SELECT
  p.id,
  d.id AS detail_id,
  p.wallet_id,
  pt.code AS policy_type,
  p.transaction_type,
  p.channel,
  p.direction,
  p.window_type,
  m.code AS measure,
  r.code AS range_parameter,
  d.range_from,
  d.range_to,
  d.operator,
  d.value,
  p.is_enforced,
  p.effective_from,
  p.effective_to,
  p.reason,
  p.created_by
FROM
  custom_policies p
  JOIN custom_policy_details d ON d.custom_policy_id = p.id
  JOIN policy_types pt ON pt.id = p.policy_type_id
  JOIN parameters r ON r.id = p.range_parameter_id
  LEFT JOIN parameters m ON m.id = p.measure_parameter_id
WHERE
  pt.kind = 'LIMIT';

-- WAIVER: parameter is 0 while the measure in the window, before the
-- transaction, is below value.
CREATE VIEW waiver_policies AS
SELECT
  p.id,
  d.id AS detail_id,
  p.policy_group_id,
  pt.code AS policy_type,
  p.transaction_type,
  p.channel,
  p.direction,
  p.window_type,
  m.code AS measure,
  r.code AS range_parameter,
  d.range_from,
  d.range_to,
  t.code AS parameter,
  d.value,
  p.is_enforced,
  p.effective_from,
  p.effective_to
FROM
  policies p
  JOIN policy_details d ON d.policy_id = p.id
  JOIN policy_types pt ON pt.id = p.policy_type_id
  JOIN parameters r ON r.id = p.range_parameter_id
  LEFT JOIN parameters m ON m.id = p.measure_parameter_id
  JOIN parameters t ON t.id = pt.parameter_id
WHERE
  pt.kind = 'WAIVER';

CREATE VIEW custom_waiver_policies AS
SELECT
  p.id,
  d.id AS detail_id,
  p.wallet_id,
  pt.code AS policy_type,
  p.transaction_type,
  p.channel,
  p.direction,
  p.window_type,
  m.code AS measure,
  r.code AS range_parameter,
  d.range_from,
  d.range_to,
  t.code AS parameter,
  d.value,
  p.is_enforced,
  p.effective_from,
  p.effective_to,
  p.reason,
  p.created_by
FROM
  custom_policies p
  JOIN custom_policy_details d ON d.custom_policy_id = p.id
  JOIN policy_types pt ON pt.id = p.policy_type_id
  JOIN parameters r ON r.id = p.range_parameter_id
  LEFT JOIN parameters m ON m.id = p.measure_parameter_id
  JOIN parameters t ON t.id = pt.parameter_id
WHERE
  pt.kind = 'WAIVER';

-- CHARGE: adds to parameter value flat or a percentage of base; cap is
-- the most charged per transaction (TRANSACTION) or per window, in measure.
CREATE VIEW charge_policies AS
SELECT
  p.id,
  d.id AS detail_id,
  p.policy_group_id,
  pt.code AS policy_type,
  p.transaction_type,
  p.channel,
  p.direction,
  p.window_type,
  m.code AS measure,
  r.code AS range_parameter,
  d.range_from,
  d.range_to,
  t.code AS parameter,
  d.value_type,
  b.code AS base,
  d.value,
  d.cap,
  p.is_enforced,
  p.effective_from,
  p.effective_to
FROM
  policies p
  JOIN policy_details d ON d.policy_id = p.id
  JOIN policy_types pt ON pt.id = p.policy_type_id
  JOIN parameters r ON r.id = p.range_parameter_id
  LEFT JOIN parameters m ON m.id = p.measure_parameter_id
  JOIN parameters t ON t.id = pt.parameter_id
  LEFT JOIN parameters b ON b.id = d.base_parameter_id
WHERE
  pt.kind = 'CHARGE';

CREATE VIEW custom_charge_policies AS
SELECT
  p.id,
  d.id AS detail_id,
  p.wallet_id,
  pt.code AS policy_type,
  p.transaction_type,
  p.channel,
  p.direction,
  p.window_type,
  m.code AS measure,
  r.code AS range_parameter,
  d.range_from,
  d.range_to,
  t.code AS parameter,
  d.value_type,
  b.code AS base,
  d.value,
  d.cap,
  p.is_enforced,
  p.effective_from,
  p.effective_to,
  p.reason,
  p.created_by
FROM
  custom_policies p
  JOIN custom_policy_details d ON d.custom_policy_id = p.id
  JOIN policy_types pt ON pt.id = p.policy_type_id
  JOIN parameters r ON r.id = p.range_parameter_id
  LEFT JOIN parameters m ON m.id = p.measure_parameter_id
  JOIN parameters t ON t.id = pt.parameter_id
  LEFT JOIN parameters b ON b.id = d.base_parameter_id
WHERE
  pt.kind = 'CHARGE';

-- ---------------------------------------------------------------------
-- audit logs: native range partitions by month via pg_partman
-- partition key (updated_at) must be part of the primary key
-- ---------------------------------------------------------------------
CREATE TABLE policy_audit_logs (
  id bigserial,
  entity text NOT NULL, -- parameter | policy_type | policy_group | policy | custom_policy
  entity_key text NOT NULL,
  action text NOT NULL, -- INSERT | UPDATE | DELETE
  old_value jsonb,
  new_value jsonb,
  updated_by text NOT NULL,
  updated_at timestamptz NOT NULL DEFAULT now(), -- partition key, must be NOT NULL
  PRIMARY KEY (id, updated_at)
)
PARTITION BY
  RANGE (updated_at);

CREATE INDEX policy_audit_logs_entity_idx ON policy_audit_logs (entity, entity_key, updated_at DESC);

-- pg_partman v5 syntax (v4 also needs p_type => 'native')
SELECT
  partman.create_parent (
    p_parent_table := 'public.policy_audit_logs',
    p_control := 'updated_at',
    p_interval := '1 month',
    p_premake := 4
  );

-- ---------------------------------------------------------------------
-- usages: running totals per wallet and scope. The scope comes from the
-- type, selectors, window and measure of the matched policy, never from a policy id, so usage
-- outlives policy edits. Stateless policies (window TRANSACTION) have no row.
-- window_start: the day (DAILY), the first day of the month (MONTHLY) or
-- 1970-01-01 (LIFETIME), in UTC.
-- Each transaction adds its measure: 1 for COUNT, the parameter's value
-- otherwise (AMOUNT: the transaction amount), or for a CHARGE capped in its
-- own parameter, the amount charged.
-- List partitions reject any window_type other than the three below.
-- ---------------------------------------------------------------------
CREATE TABLE usages (
  wallet_id text NOT NULL,
  policy_type_id bigint NOT NULL REFERENCES policy_types (id) ON DELETE RESTRICT,
  transaction_type text NOT NULL DEFAULT 'ALL',
  channel text NOT NULL DEFAULT 'ALL',
  direction text NOT NULL DEFAULT 'ALL',
  window_type text NOT NULL,
  parameter_id bigint NOT NULL REFERENCES parameters (id) ON DELETE RESTRICT, -- the measure
  window_start date NOT NULL,
  value numeric(24, 4) NOT NULL DEFAULT 0,
  PRIMARY KEY (
    wallet_id,
    policy_type_id,
    transaction_type,
    channel,
    direction,
    window_type,
    parameter_id,
    window_start
  )
)
PARTITION BY
  LIST (window_type);

CREATE TABLE usage_daily PARTITION OF usages
  FOR VALUES IN ('DAILY') PARTITION BY RANGE (window_start);

CREATE TABLE usage_monthly PARTITION OF usages
  FOR VALUES IN ('MONTHLY') WITH (fillfactor = 75);

CREATE TABLE usage_lifetime PARTITION OF usages
  FOR VALUES IN ('LIFETIME') WITH (fillfactor = 75);

-- storage parameters cannot be set on a partitioned parent; the template
-- carries fillfactor to the daily partitions that pg_partman creates
CREATE TABLE usage_daily_template
  (LIKE usages INCLUDING DEFAULTS INCLUDING CONSTRAINTS INCLUDING INDEXES)
  WITH (fillfactor = 75);

SELECT
  partman.create_parent (
    p_parent_table := 'public.usage_daily',
    p_control := 'window_start',
    p_interval := '1 day',
    p_premake := 7,
    p_template_table := 'public.usage_daily_template'
  );

-- ---------------------------------------------------------------------
-- reservations: one row per request, partitioned monthly on created_at.
-- request_id is unique per partition (via the template table): Postgres
-- cannot enforce a unique index without the partition key on the parent.
-- status: PROCESSING | RESERVED | RELEASED | REJECTED | FAILED
-- ---------------------------------------------------------------------
CREATE TABLE reservations (
  id uuid NOT NULL, -- UUIDv7 from the application
  request_id text NOT NULL, -- the caller's requestId (uuid string or any string)
  status text NOT NULL,
  transaction_type text NOT NULL,
  channel text NOT NULL DEFAULT 'ALL',
  currency varchar(3) NOT NULL,
  amount numeric(24, 4) NOT NULL,
  sender_wallet_id text NOT NULL,
  sender_wallet_type text NOT NULL,
  sender_tier text NOT NULL,
  receiver_wallet_id text NOT NULL,
  receiver_wallet_type text NOT NULL,
  receiver_tier text NOT NULL,
  result jsonb, -- the response; null while PROCESSING
  created_at timestamptz NOT NULL DEFAULT now(), -- partition key, must be NOT NULL
  updated_at timestamptz,
  PRIMARY KEY (id, created_at)
)
PARTITION BY
  RANGE (created_at);

CREATE INDEX reservations_processing_idx ON reservations (created_at)
WHERE
  status = 'PROCESSING';

CREATE TABLE reservations_template
  (LIKE reservations INCLUDING DEFAULTS INCLUDING CONSTRAINTS);

ALTER TABLE reservations_template ADD UNIQUE (request_id);

SELECT
  partman.create_parent (
    p_parent_table := 'public.reservations',
    p_control := 'created_at',
    p_interval := '1 month',
    p_premake := 4,
    p_template_table := 'public.reservations_template'
  );

-- ---------------------------------------------------------------------
-- usage_ledger: immutable journal of every change to usages, one row per
-- reservation x entry_type x wallet x scope. RESERVE adds delta, RELEASE
-- records the reversal with a negative delta, so for every usages row
-- value = sum(delta) of its ledger rows. Each row copies the full key of
-- the usages row it touched plus a snapshot of the policy that applied;
-- snapshot columns have no foreign keys on purpose.
-- Partitioned monthly on reservation_created_at, so every entry of a
-- reservation lives in the same month as the reservation itself.
-- entry_type: RESERVE | RELEASE
-- ---------------------------------------------------------------------
CREATE TABLE usage_ledger (
  reservation_id uuid NOT NULL,
  reservation_created_at timestamptz NOT NULL,
  entry_type text NOT NULL,
  wallet_id text NOT NULL,
  policy_type_id bigint NOT NULL REFERENCES policy_types (id) ON DELETE RESTRICT,
  transaction_type text NOT NULL,
  channel text NOT NULL,
  direction text NOT NULL,
  window_type text NOT NULL,
  parameter_id bigint NOT NULL REFERENCES parameters (id) ON DELETE RESTRICT, -- the measure
  window_start date NOT NULL,
  delta numeric(24, 4) NOT NULL, -- RESERVE: what the measure added; RELEASE: the negation
  -- audit snapshot
  policy_id bigint, -- id in policies or custom_policies (shared policy_id_seq)
  policy_type_code text NOT NULL,
  operator text,
  limit_value numeric(24, 4),
  value_after numeric(24, 4) NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (
    reservation_id,
    reservation_created_at,
    entry_type,
    wallet_id,
    policy_type_id,
    transaction_type,
    channel,
    direction,
    window_type,
    parameter_id
  ),
  FOREIGN KEY (reservation_id, reservation_created_at)
    REFERENCES reservations (id, created_at) ON DELETE RESTRICT
)
PARTITION BY
  RANGE (reservation_created_at);

SELECT
  partman.create_parent (
    p_parent_table := 'public.usage_ledger',
    p_control := 'reservation_created_at',
    p_interval := '1 month',
    p_premake := 4
  );

CREATE TABLE outbox (
  id bigserial PRIMARY KEY,
  event_type text NOT NULL,
  event_key text NOT NULL,
  payload jsonb NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  published_at timestamptz
);

CREATE INDEX outbox_unpublished_idx ON outbox (id)
WHERE
  published_at IS NULL;

-- ---------------------------------------------------------------------
-- updated_at triggers: fire only when the row actually changed
-- ---------------------------------------------------------------------
CREATE TRIGGER parameters_set_updated_at
BEFORE UPDATE ON parameters FOR EACH ROW WHEN (OLD.* IS DISTINCT FROM NEW.*)
EXECUTE FUNCTION set_updated_at ();

CREATE TRIGGER policy_types_set_updated_at
BEFORE UPDATE ON policy_types FOR EACH ROW WHEN (OLD.* IS DISTINCT FROM NEW.*)
EXECUTE FUNCTION set_updated_at ();

CREATE TRIGGER policy_groups_set_updated_at
BEFORE UPDATE ON policy_groups FOR EACH ROW WHEN (OLD.* IS DISTINCT FROM NEW.*)
EXECUTE FUNCTION set_updated_at ();

CREATE TRIGGER policies_set_updated_at
BEFORE UPDATE ON policies FOR EACH ROW WHEN (OLD.* IS DISTINCT FROM NEW.*)
EXECUTE FUNCTION set_updated_at ();

CREATE TRIGGER custom_policies_set_updated_at
BEFORE UPDATE ON custom_policies FOR EACH ROW WHEN (OLD.* IS DISTINCT FROM NEW.*)
EXECUTE FUNCTION set_updated_at ();

CREATE TRIGGER reservations_set_updated_at
BEFORE UPDATE ON reservations FOR EACH ROW WHEN (OLD.* IS DISTINCT FROM NEW.*)
EXECUTE FUNCTION set_updated_at ();

