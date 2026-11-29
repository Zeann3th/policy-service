-- e2e seed: policy groups per wallet type and tier, system limits / fees /
-- waivers / discounts / tax, and custom policies for half of 1000 wallets.
-- Idempotent: safe to run on every `docker compose up`.
--
-- Wallet scheme, shared with e2e/k6/lib.js (keep both in sync):
--   id    e2e-w-0001 .. e2e-w-1000
--   type  MERCHANT when i % 10 = 0, else PERSONAL
--   tier  T1 when i % 3 = 1, T2 when i % 3 = 2, T3 when i % 3 = 0
--   custom policies for i <= 500, profile = i % 5 (see below)
--   currency VND

CREATE EXTENSION IF NOT EXISTS pg_stat_statements;

-- Uses only the baseline catalog: the parameters (AMOUNT, COUNT, BALANCE,
-- FEE, FEE_DISCOUNT, CASHBACK, DISCOUNT, NET_FEE, TAX) and the policy
-- types, which carry each policy's kind and the parameter it acts on
-- (TXN_FEE adds to FEE, TXN_DISCOUNT to FEE_DISCOUNT, TXN_CASHBACK to
-- CASHBACK, TXN_TAX to TAX; NO_FEE_TRANSACTION waives FEE). Each policy is
-- one rule with one detail for every amount (range 0 to no end, range
-- parameter AMOUNT); parameters are named by code here:
--   enforced  false: config only (balance limits for the accounting service)
--   measure   what a LIMIT / WAIVER measures, or what a charge window cap
--             counts (BALANCE limits are served for the accounting service,
--             not enforced on reserve)
--   base      what a charge percentage is of (NULL = flat amount); the
--             detail's value_type follows from it
--   operator  how a LIMIT compares (NULL for WAIVER and charges)
--   cap       most a charge takes per transaction, or per window (NULL = no cap)
-- A policy's detail is written with it, so a re-run (policy already there)
-- adds neither.

INSERT INTO policy_groups (wallet_type, currency, tier)
SELECT w, 'VND', t
FROM unnest(ARRAY['PERSONAL', 'MERCHANT']) w, unnest(ARRAY['T1', 'T2', 'T3']) t
ON CONFLICT (wallet_type, currency, tier) DO NOTHING;

-- System policies. factor scales TXN_MAX / TOTAL_MAX by tier (T1 1x, T2 5x,
-- T3 20x); merchants receive 10x more per day.
WITH g AS (
  SELECT id, wallet_type, tier,
         CASE tier WHEN 'T1' THEN 1 WHEN 'T2' THEN 5 ELSE 20 END AS factor
  FROM policy_groups WHERE currency = 'VND'
), rules (code, enforced, transaction_type, direction, window_type, measure, base, operator, value, cap, only_tier, only_type) AS (
  VALUES
    -- code, enforced, txn type, side, window, measure, base, op, value, cap, tier, wallet type
    -- sender (OUT)
    ('COIN_MIN',            false,  'ALL',       'OUT',  'TRANSACTION',  'BALANCE',  NULL,       'GTE',  0::numeric,    NULL::numeric,  NULL,  NULL),
    ('TXN_MIN',             true,   'ALL',       'OUT',  'TRANSACTION',  'AMOUNT',   NULL,       'GTE',  1000,          NULL,           NULL,  NULL),
    ('TXN_MAX',             true,   'ALL',       'OUT',  'TRANSACTION',  'AMOUNT',   NULL,       'LTE',  20000000,      NULL,           NULL,  NULL),
    ('TOTAL_MAX',           true,   'ALL',       'OUT',  'DAILY',        'AMOUNT',   NULL,       'LTE',  100000000,     NULL,           NULL,  NULL),
    ('TOTAL_MAX',           true,   'ALL',       'OUT',  'MONTHLY',      'AMOUNT',   NULL,       'LTE',  1000000000,    NULL,           NULL,  NULL),
    ('TOTAL_MAX',           true,   'ALL',       'OUT',  'DAILY',        'COUNT',    NULL,       'LTE',  2000,          NULL,           NULL,  NULL),
    ('NO_FEE_TRANSACTION',  true,   'TRANSFER',  'OUT',  'MONTHLY',      'COUNT',    NULL,       NULL,   5,             NULL,           NULL,  NULL),
    ('TXN_FEE',             true,   'TRANSFER',  'OUT',  'TRANSACTION',  NULL,       NULL,       NULL,   1100,          NULL,           NULL,  NULL),
    ('TXN_FEE',             true,   'PAYMENT',   'OUT',  'TRANSACTION',  NULL,       'AMOUNT',   NULL,   0.5,           NULL,           NULL,  NULL),
    ('TXN_DISCOUNT',        true,   'ALL',       'OUT',  'TRANSACTION',  NULL,       'FEE',      NULL,   10,            NULL,           'T3',  NULL),
    ('TXN_TAX',             true,   'ALL',       'OUT',  'TRANSACTION',  NULL,       'NET_FEE',  NULL,   10,            NULL,           NULL,  NULL),
    -- receiver (IN)
    ('COIN_MAX',            false,  'ALL',       'IN',   'TRANSACTION',  'BALANCE',  NULL,       'LTE',  100000000000,  NULL,           NULL,  NULL),
    ('TOTAL_MAX',           true,   'ALL',       'IN',   'DAILY',        'AMOUNT',   NULL,       'LTE',  500000000,     NULL,           NULL,  NULL),
    ('TXN_FEE',             true,   'PAYMENT',   'IN',   'TRANSACTION',  NULL,       'AMOUNT',   NULL,   1,             NULL,           NULL,  'MERCHANT')
), picked AS (
  SELECT g.id AS policy_group_id, pt.id AS policy_type_id, pt.kind, r.transaction_type, r.direction, r.window_type,
         r.enforced, m.id AS measure_parameter_id, b.id AS base_parameter_id, r.operator, r.cap,
         CASE
           WHEN r.code IN ('TXN_MAX', 'TOTAL_MAX')
             THEN r.value * g.factor * CASE WHEN r.direction = 'IN' AND g.wallet_type = 'MERCHANT' THEN 10 ELSE 1 END
           ELSE r.value
         END AS value
  FROM g
  CROSS JOIN rules r
  JOIN policy_types pt ON pt.code = r.code
  LEFT JOIN parameters m ON m.code = r.measure
  LEFT JOIN parameters b ON b.code = r.base
  WHERE (r.only_tier IS NULL OR r.only_tier = g.tier)
    AND (r.only_type IS NULL OR r.only_type = g.wallet_type)
), inserted AS (
  INSERT INTO policies (policy_group_id, policy_type_id, transaction_type, channel, direction, window_type, is_enforced,
                        measure_parameter_id, range_parameter_id)
  SELECT policy_group_id, policy_type_id, transaction_type, 'ALL', direction, window_type, enforced,
         measure_parameter_id, (SELECT id FROM parameters WHERE code = 'AMOUNT')
  FROM picked
  ON CONFLICT (policy_group_id, policy_type_id, transaction_type, channel, direction, window_type, measure_parameter_id) DO NOTHING
  RETURNING id, policy_group_id, policy_type_id, transaction_type, direction, window_type, measure_parameter_id
)
INSERT INTO policy_details (policy_id, value_type, base_parameter_id, operator, value, cap)
SELECT i.id,
       CASE WHEN p.kind = 'CHARGE' THEN CASE WHEN p.base_parameter_id IS NULL THEN 'FLAT' ELSE 'PERCENTAGE' END END,
       p.base_parameter_id, p.operator, p.value, p.cap
FROM inserted i
JOIN picked p ON p.policy_group_id = i.policy_group_id AND p.policy_type_id = i.policy_type_id
  AND p.transaction_type = i.transaction_type AND p.direction = i.direction AND p.window_type = i.window_type
  AND p.measure_parameter_id IS NOT DISTINCT FROM i.measure_parameter_id;

-- Custom policies for wallets 1..500, by profile = i % 5:
--   0 TIGHT     daily OUT total 2,000,000 (overrides system; produces REJECTED)
--   1 VIP       daily OUT total 10B and per-txn max 500M (overrides system)
--   2 FEE_FREE  1,000,000 free TRANSFERs a month (overrides the waiver), and
--               1% cashback on PAYMENT, at most 50,000 a month (the cap
--               counts what it gave: measure CASHBACK)
--   3 PROMO     flat fee 2,000 with 50% discount (fee override + new discount)
--   4 APP_CAP   extra APP-channel daily cap 5,000,000 and 50 txns/day
-- Every 50th wallet also has an expired override that must be ignored.
WITH w AS (
  SELECT i, format('e2e-w-%s', lpad(i::text, 4, '0')) AS wallet_id
  FROM generate_series(1, 500) i
), customs (profile, code, transaction_type, channel, direction, window_type, measure, base, operator, value, cap) AS (
  VALUES
    -- profile, code, txn type, channel, side, window, measure, base, op, value, cap
    (0,  'TOTAL_MAX',           'ALL',       'ALL',  'OUT',  'DAILY',        'AMOUNT',    NULL,      'LTE',  2000000::numeric,  NULL::numeric),
    (1,  'TOTAL_MAX',           'ALL',       'ALL',  'OUT',  'DAILY',        'AMOUNT',    NULL,      'LTE',  10000000000,       NULL),
    (1,  'TXN_MAX',             'ALL',       'ALL',  'OUT',  'TRANSACTION',  'AMOUNT',    NULL,      'LTE',  500000000,         NULL),
    (2,  'NO_FEE_TRANSACTION',  'TRANSFER',  'ALL',  'OUT',  'MONTHLY',      'COUNT',     NULL,      NULL,   1000000,           NULL),
    (2,  'TXN_CASHBACK',        'PAYMENT',   'ALL',  'OUT',  'MONTHLY',      'CASHBACK',  'AMOUNT',  NULL,   1,                 50000),
    (3,  'TXN_FEE',             'TRANSFER',  'ALL',  'OUT',  'TRANSACTION',  NULL,        NULL,      NULL,   2000,              NULL),
    (3,  'TXN_DISCOUNT',        'ALL',       'ALL',  'OUT',  'TRANSACTION',  NULL,        'FEE',     NULL,   50,                NULL),
    (4,  'TOTAL_MAX',           'ALL',       'APP',  'OUT',  'DAILY',        'AMOUNT',    NULL,      'LTE',  5000000,           NULL),
    (4,  'TOTAL_MAX',           'ALL',       'ALL',  'OUT',  'DAILY',        'COUNT',     NULL,      'LTE',  50,                NULL)
), picked AS (
  SELECT w.wallet_id, pt.id AS policy_type_id, pt.kind, c.profile, c.transaction_type, c.channel, c.direction, c.window_type,
         m.id AS measure_parameter_id, b.id AS base_parameter_id, c.operator, c.value, c.cap
  FROM w
  JOIN customs c ON c.profile = w.i % 5
  JOIN policy_types pt ON pt.code = c.code
  LEFT JOIN parameters m ON m.code = c.measure
  LEFT JOIN parameters b ON b.code = c.base
), inserted AS (
  INSERT INTO custom_policies (wallet_id, policy_type_id, transaction_type, channel, direction, window_type,
                               measure_parameter_id, range_parameter_id, effective_from, reason, created_by)
  SELECT wallet_id, policy_type_id, transaction_type, channel, direction, window_type,
         measure_parameter_id, (SELECT id FROM parameters WHERE code = 'AMOUNT'),
         now() - interval '1 day', format('e2e profile %s', profile), 'e2e-seed'
  FROM picked
  ON CONFLICT (wallet_id, policy_type_id, transaction_type, channel, direction, window_type, measure_parameter_id) DO NOTHING
  RETURNING id, wallet_id, policy_type_id, transaction_type, channel, direction, window_type, measure_parameter_id
)
INSERT INTO custom_policy_details (custom_policy_id, value_type, base_parameter_id, operator, value, cap)
SELECT i.id,
       CASE WHEN p.kind = 'CHARGE' THEN CASE WHEN p.base_parameter_id IS NULL THEN 'FLAT' ELSE 'PERCENTAGE' END END,
       p.base_parameter_id, p.operator, p.value, p.cap
FROM inserted i
JOIN picked p ON p.wallet_id = i.wallet_id AND p.policy_type_id = i.policy_type_id
  AND p.transaction_type = i.transaction_type AND p.channel = i.channel AND p.direction = i.direction
  AND p.window_type = i.window_type AND p.measure_parameter_id IS NOT DISTINCT FROM i.measure_parameter_id;

-- Expired: would block everything if it were applied.
WITH inserted AS (
  INSERT INTO custom_policies (wallet_id, policy_type_id, transaction_type, channel, direction, window_type,
                               measure_parameter_id, range_parameter_id, effective_from, effective_to, reason, created_by)
  SELECT format('e2e-w-%s', lpad(i::text, 4, '0')), pt.id, 'ALL', 'ALL', 'OUT', 'TRANSACTION', a.id, a.id,
         now() - interval '30 days', now() - interval '1 day', 'e2e expired', 'e2e-seed'
  FROM generate_series(50, 500, 50) i
  JOIN policy_types pt ON pt.code = 'TXN_MAX'
  JOIN parameters a ON a.code = 'AMOUNT'
  ON CONFLICT (wallet_id, policy_type_id, transaction_type, channel, direction, window_type, measure_parameter_id) DO NOTHING
  RETURNING id
)
INSERT INTO custom_policy_details (custom_policy_id, operator, value)
SELECT id, 'LTE', 1 FROM inserted;

SELECT
  (SELECT count(*) FROM policy_groups) AS groups,
  (SELECT count(*) FROM policies) AS policies,
  (SELECT count(*) FROM policy_details) AS policy_details,
  (SELECT count(DISTINCT wallet_id) FROM custom_policies) AS custom_wallets,
  (SELECT count(*) FROM custom_policies) AS custom_policies,
  (SELECT count(*) FROM custom_policy_details) AS custom_policy_details;
