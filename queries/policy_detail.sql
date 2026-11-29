-- A policy's details are written with it: created after the policy, and
-- replaced as a whole when it changes.

-- name: CreatePolicyDetail :one
INSERT INTO policy_details
  (policy_id, range_from, range_to, value_type, base_parameter_id, operator, value, cap)
VALUES
  (sqlc.arg(policy_id), sqlc.arg(range_from), sqlc.narg(range_to), sqlc.narg(value_type), sqlc.narg(base_parameter_id),
   sqlc.narg(operator), sqlc.arg(value), sqlc.narg(cap))
RETURNING *;

-- name: ListPolicyDetails :many
-- The details of the given policies, each policy's in range order.
SELECT * FROM policy_details
WHERE policy_id = ANY(sqlc.arg(policy_ids)::bigint[])
ORDER BY policy_id, range_from;

-- name: DeletePolicyDetails :many
DELETE FROM policy_details WHERE policy_id = $1 RETURNING *;

-- name: CreateCustomPolicyDetail :one
INSERT INTO custom_policy_details
  (custom_policy_id, range_from, range_to, value_type, base_parameter_id, operator, value, cap)
VALUES
  (sqlc.arg(custom_policy_id), sqlc.arg(range_from), sqlc.narg(range_to), sqlc.narg(value_type), sqlc.narg(base_parameter_id),
   sqlc.narg(operator), sqlc.arg(value), sqlc.narg(cap))
RETURNING *;

-- name: ListCustomPolicyDetails :many
SELECT * FROM custom_policy_details
WHERE custom_policy_id = ANY(sqlc.arg(custom_policy_ids)::bigint[])
ORDER BY custom_policy_id, range_from;

-- name: DeleteCustomPolicyDetails :many
DELETE FROM custom_policy_details WHERE custom_policy_id = $1 RETURNING *;
