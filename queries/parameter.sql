-- name: CreateParameter :one
INSERT INTO parameters (code, description, source, expression, reported, active)
VALUES (upper(CAST(sqlc.arg(code) AS text)), sqlc.narg(description), sqlc.arg(source), sqlc.narg(expression),
        sqlc.arg(reported), sqlc.arg(active))
RETURNING *;

-- name: GetParameterByID :one
SELECT * FROM parameters WHERE id = $1;

-- name: GetParameterByIDForUpdate :one
SELECT * FROM parameters WHERE id = $1 FOR UPDATE;

-- name: ListParameters :many
SELECT * FROM parameters ORDER BY id LIMIT sqlc.arg(page_limit) OFFSET sqlc.arg(page_offset);

-- name: CountParameters :one
SELECT count(*) FROM parameters;

-- name: ListAllParameters :many
-- The whole catalog, in id order: what the engine computes from.
SELECT * FROM parameters ORDER BY id;

-- name: UpdateParameter :one
UPDATE parameters
SET description = sqlc.narg(description), expression = sqlc.narg(expression), reported = sqlc.arg(reported),
    active = sqlc.arg(active), updated_at = now()
WHERE id = sqlc.arg(id) RETURNING *;

-- name: DeleteParameter :one
DELETE FROM parameters WHERE id = $1 RETURNING *;

-- name: ListPolicyDependencies :many
-- What each parameter depends on through the system and custom policies
-- acting on it (their type's parameter): their range, their measure (unless
-- it is the parameter itself: a charge capped in what it charged) and their
-- details' bases. exclude_policy_id leaves out a policy being rewritten.
SELECT pt.parameter_id AS parameter_id, p.range_parameter_id AS input_id
FROM policies p JOIN policy_types pt ON pt.id = p.policy_type_id
WHERE pt.parameter_id IS NOT NULL AND p.id <> sqlc.arg(exclude_policy_id)
UNION
SELECT pt.parameter_id, p.measure_parameter_id
FROM policies p JOIN policy_types pt ON pt.id = p.policy_type_id
WHERE pt.parameter_id IS NOT NULL AND p.measure_parameter_id IS NOT NULL
  AND p.measure_parameter_id <> pt.parameter_id AND p.id <> sqlc.arg(exclude_policy_id)
UNION
SELECT pt.parameter_id, d.base_parameter_id
FROM policy_details d JOIN policies p ON p.id = d.policy_id JOIN policy_types pt ON pt.id = p.policy_type_id
WHERE pt.parameter_id IS NOT NULL AND d.base_parameter_id IS NOT NULL AND p.id <> sqlc.arg(exclude_policy_id)
UNION
SELECT pt.parameter_id, p.range_parameter_id
FROM custom_policies p JOIN policy_types pt ON pt.id = p.policy_type_id
WHERE pt.parameter_id IS NOT NULL AND p.id <> sqlc.arg(exclude_policy_id)
UNION
SELECT pt.parameter_id, p.measure_parameter_id
FROM custom_policies p JOIN policy_types pt ON pt.id = p.policy_type_id
WHERE pt.parameter_id IS NOT NULL AND p.measure_parameter_id IS NOT NULL
  AND p.measure_parameter_id <> pt.parameter_id AND p.id <> sqlc.arg(exclude_policy_id)
UNION
SELECT pt.parameter_id, d.base_parameter_id
FROM custom_policy_details d JOIN custom_policies p ON p.id = d.custom_policy_id JOIN policy_types pt ON pt.id = p.policy_type_id
WHERE pt.parameter_id IS NOT NULL AND d.base_parameter_id IS NOT NULL AND p.id <> sqlc.arg(exclude_policy_id);
