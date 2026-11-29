package postgres

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"
	"github.com/zeann3th/policy-service/internal/core"
	"github.com/zeann3th/policy-service/internal/core/policy"
	codegen "github.com/zeann3th/policy-service/internal/infrastructure/postgres/codegen"
)

func TestSQLAndCodegenContracts(t *testing.T) {
	queryDir := filepath.Clean("../../../queries")
	policyQuery, err := os.ReadFile(filepath.Join(queryDir, "policy_config.sql"))
	if err != nil {
		t.Fatal(err)
	}
	policySQL := strings.ReplaceAll(string(policyQuery), "\r\n", "\n")
	for _, want := range []string{
		"cp.measure_parameter_id",
		"cp.range_parameter_id",
		"pt.parameter_id",
		"-- name: GetActiveCustomPolicies :many",
		"JOIN policy_types pt ON pt.id = cp.policy_type_id",
		"cp.wallet_id = $1",
		"cp.effective_from <= now()",
		"cp.effective_to IS NULL",
		"cp.effective_to > now()",
	} {
		if !strings.Contains(policySQL, want) {
			t.Fatalf("policy_config.sql missing %q", want)
		}
	}
	if strings.Count(policySQL, "pt.active = true") != 2 {
		t.Fatal("resolver queries must exclude inactive policy types")
	}

	queries := map[string][]string{
		"policy_type.sql":   {"CreatePolicyType", "GetPolicyTypeByID", "ListPolicyTypes", "CountPolicyTypes", "UpdatePolicyType", "DeletePolicyType", "ORDER BY id"},
		"policy_group.sql":  {"CreatePolicyGroup", "GetPolicyGroupByID", "DeletePolicyGroup"},
		"policy.sql":        {"CreatePolicy", "GetPolicyByID", "ListPolicies", "CountPolicies", "UpdatePolicy", "DeletePolicy", "policy_group_id", "ORDER BY id"},
		"custom_policy.sql": {"CreateCustomPolicy", "GetCustomPolicyByID", "ListCustomPolicies", "CountCustomPolicies", "UpdateCustomPolicy", "DeleteCustomPolicy", "wallet_id", "ORDER BY id"},
		"policy_detail.sql": {"CreatePolicyDetail", "ListPolicyDetails", "DeletePolicyDetails", "CreateCustomPolicyDetail", "ListCustomPolicyDetails", "DeleteCustomPolicyDetails", "ORDER BY policy_id, range_from", "ORDER BY custom_policy_id, range_from"},
		"audit.sql":         {"CreatePolicyAuditLog", "old_value", "new_value", "updated_by"},
		"parameter.sql":     {"CreateParameter", "GetParameterByID", "ListParameters", "CountParameters", "ListAllParameters", "UpdateParameter", "DeleteParameter", "ListPolicyDependencies", "exclude_policy_id"},
	}
	for name, fragments := range queries {
		data, err := os.ReadFile(filepath.Join(queryDir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		for _, fragment := range fragments {
			if !strings.Contains(string(data), fragment) {
				t.Errorf("%s missing %q", name, fragment)
			}
		}
	}

	config, err := os.ReadFile("../../../sqlc.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(config), `out: "internal/infrastructure/postgres/codegen"`) {
		t.Fatal("sqlc output must use internal/infrastructure/postgres/codegen")
	}
}

func readSQL(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(data), "\r\n", "\n")
}

func TestPolicySchemaForeignKeysAndIDs(t *testing.T) {
	sql := readSQL(t, "../../../schema.sql")
	for _, want := range []string{
		"CREATE TABLE parameters",
		"CREATE TABLE policy_types",
		"REFERENCES parameters (id) ON DELETE RESTRICT",
		"CREATE TABLE policy_groups",
		"CREATE TABLE policies",
		"CREATE TABLE custom_policies",
		"CREATE TABLE policy_details",
		"CREATE TABLE custom_policy_details",
		"REFERENCES policies (id) ON DELETE CASCADE",
		"REFERENCES custom_policies (id) ON DELETE CASCADE",
		"CREATE TABLE policy_audit_logs",
		"CREATE TABLE usages",
		"CREATE TABLE reservations",
		"CREATE TABLE usage_ledger",
		"CREATE TABLE outbox",
		"REFERENCES policy_groups (id) ON DELETE CASCADE",
		"REFERENCES policy_types (id) ON DELETE CASCADE",
		"REFERENCES policy_types (id) ON DELETE RESTRICT",
		"REFERENCES reservations (id, created_at) ON DELETE RESTRICT",
		"id uuid NOT NULL",
		"p_parent_table := 'public.reservations'",
		"p_parent_table := 'public.usage_ledger'",
		"ALTER TABLE reservations_template ADD UNIQUE (request_id)",
		"entry_type text NOT NULL",
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("schema.sql missing %q", want)
		}
	}
	for _, unwanted := range []string{"CHECK (", "counters"} {
		if strings.Contains(sql, unwanted) {
			t.Errorf("schema.sql must not contain %q", unwanted)
		}
	}
	if strings.Count(sql, "id bigint PRIMARY KEY DEFAULT nextval('policy_id_seq')") != 2 {
		t.Error("policies and custom_policies must share policy_id_seq")
	}
	if strings.Contains(sql, "CREATE TABLE units") || strings.Contains(sql, "unit_id") {
		t.Error("units are parameters now")
	}
	policyTypes := sql[strings.Index(sql, "CREATE TABLE policy_types ("):strings.Index(sql, "INSERT INTO policy_types")]
	if !strings.Contains(policyTypes, "parameter_id bigint REFERENCES parameters (id) ON DELETE RESTRICT") {
		t.Error("policy_types must say what parameter they act on")
	}
	for _, field := range []string{"window", "measure", "base", "operator", "cap"} {
		if strings.Contains(policyTypes, field) {
			t.Errorf("policy_types must not define %s: it belongs to the policy", field)
		}
	}
	for _, table := range []string{"policy_details", "custom_policy_details"} {
		block := sql[strings.Index(sql, "CREATE TABLE "+table+" ("):]
		block = block[:strings.Index(block, ");")]
		for _, want := range []string{"range_from numeric(24, 4) NOT NULL DEFAULT 0", "range_to numeric(24, 4),", "value_type text,", "base_parameter_id bigint REFERENCES parameters (id) ON DELETE RESTRICT", "operator text,", "value numeric(24, 4) NOT NULL", "cap numeric(24, 4),"} {
			if !strings.Contains(block, want) {
				t.Errorf("%s must define %q", table, want)
			}
		}
	}
	for _, table := range []string{"policies", "custom_policies"} {
		block := sql[strings.Index(sql, "CREATE TABLE "+table+" ("):strings.Index(sql, "CREATE UNIQUE INDEX "+table+"_identity_idx")]
		for _, want := range []string{"window_type text NOT NULL DEFAULT 'TRANSACTION'", "measure_parameter_id bigint REFERENCES parameters (id) ON DELETE RESTRICT", "range_parameter_id bigint NOT NULL REFERENCES parameters (id) ON DELETE RESTRICT"} {
			if !strings.Contains(block, want) {
				t.Errorf("%s must define %q", table, want)
			}
		}
		for _, numbers := range []string{"value", "base", "operator", "cap"} {
			if strings.Contains(block, "\n  "+numbers+" ") {
				t.Errorf("%s must not define %s: it belongs to the details", table, numbers)
			}
		}
		identity := sql[strings.Index(sql, "CREATE UNIQUE INDEX "+table+"_identity_idx"):]
		identity = identity[:strings.Index(identity, ";")]
		if !strings.Contains(identity, "measure_parameter_id\n) NULLS NOT DISTINCT") {
			t.Errorf("%s identity must include measure_parameter_id with NULLS NOT DISTINCT", table)
		}
	}
}

func TestBaselineMigrationMatchesSchema(t *testing.T) {
	migration := readSQL(t, "../../../migrations/00001_baseline.sql")
	up := migration[strings.Index(migration, "-- updated_at stays NULL"):strings.Index(migration, "-- +goose Down")]
	up = strings.NewReplacer("-- +goose StatementBegin\n", "", "-- +goose StatementEnd\n", "").Replace(up)
	if up != readSQL(t, "../../../schema.sql") {
		t.Fatal("schema.sql must match the Up section of migrations/00001_baseline.sql")
	}
}

type fakePolicyQueries struct {
	groupErr    error
	userRows    []codegen.GetActiveCustomPoliciesRow
	userError   error
	userDetails []codegen.CustomPolicyDetail
	groupRows   []codegen.GetPoliciesByGroupIDRow
	details     []codegen.PolicyDetail
}

func (q *fakePolicyQueries) ListPolicyDetails(context.Context, []int64) ([]codegen.PolicyDetail, error) {
	return q.details, nil
}

func (q *fakePolicyQueries) ListCustomPolicyDetails(context.Context, []int64) ([]codegen.CustomPolicyDetail, error) {
	return q.userDetails, nil
}

func (q *fakePolicyQueries) GetActiveCustomPolicies(context.Context, string) ([]codegen.GetActiveCustomPoliciesRow, error) {
	return q.userRows, q.userError
}

func (q *fakePolicyQueries) GetPolicyGroupID(context.Context, codegen.GetPolicyGroupIDParams) (int64, error) {
	return 0, q.groupErr
}

func (q *fakePolicyQueries) GetPoliciesByGroupID(context.Context, int64) ([]codegen.GetPoliciesByGroupIDRow, error) {
	return q.groupRows, nil
}

func (q *fakePolicyQueries) GetNextPolicyStart(context.Context, int64) (time.Time, error) {
	return time.Time{}, pgx.ErrNoRows
}

func TestGetNextPolicyStartWithoutScheduleIsNil(t *testing.T) {
	next, err := (&PolicyStore{resolverQueries: &fakePolicyQueries{}}).GetNextPolicyStart(context.Background(), 1)
	if err != nil || next != nil {
		t.Fatalf("GetNextPolicyStart() = %v, %v", next, err)
	}
}

func TestGetPolicyGroupIDReturnsNotFound(t *testing.T) {
	store := &PolicyStore{resolverQueries: &fakePolicyQueries{groupErr: pgx.ErrNoRows}}

	_, err := store.GetGroupID(context.Background(), "PERSONAL", "USD", "TIER_1")
	if !errors.Is(err, core.ErrNotFound) || !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("GetPolicyGroupID() error = %v", err)
	}
}

func TestGetActiveCustomPoliciesMapsGeneratedRows(t *testing.T) {
	effectiveTo := time.Now().Add(time.Hour)
	amount := int64(1)
	rows := []codegen.GetActiveCustomPoliciesRow{{
		ID:                 9,
		WalletID:           "wallet-123",
		PolicyTypeID:       7,
		PolicyType:         "TXN_MAX",
		TransactionType:    "TRANSFER_OUT",
		Channel:            "USSD",
		Direction:          "OUT",
		WindowType:         "DAILY",
		MeasureParameterID: &amount,
		RangeParameterID:   amount,
		EffectiveFrom:      time.Now(),
		EffectiveTo:        &effectiveTo,
	}}
	details := []codegen.CustomPolicyDetail{{ID: 90, CustomPolicyID: 9, Operator: text(policy.OpLTE), Value: decimal.RequireFromString("100000")}}
	store := &PolicyStore{resolverQueries: &fakePolicyQueries{userRows: rows, userDetails: details}}

	values, err := store.GetActiveCustomPolicies(context.Background(), "wallet-123")
	if err != nil {
		t.Fatalf("GetActiveCustomPolicies() error = %v", err)
	}
	if len(values) != 1 {
		t.Fatalf("GetActiveCustomPolicies() length = %d", len(values))
	}
	value := values[0]
	if value.PolicyTypeID != rows[0].PolicyTypeID ||
		value.PolicyType != rows[0].PolicyType ||
		value.MeasureParameterID == nil || *value.MeasureParameterID != amount ||
		value.RangeParameterID != amount ||
		value.TransactionType != rows[0].TransactionType ||
		value.Channel != rows[0].Channel ||
		value.Direction != policy.DirectionOut ||
		value.WindowType != policy.WindowDaily ||
		len(value.Details) != 1 ||
		value.Details[0].ID != 90 ||
		value.Details[0].BaseParameterID != nil ||
		value.Details[0].Operator != policy.OpLTE ||
		!value.Details[0].Value.Equal(details[0].Value) {
		t.Fatalf("GetActiveCustomPolicies() value = %#v", value)
	}
}

func TestGetPoliciesByGroupIDMapsRowsAndDetails(t *testing.T) {
	rows := []codegen.GetPoliciesByGroupIDRow{
		{
			ID:               3,
			PolicyGroupID:    42,
			PolicyTypeID:     7,
			PolicyType:       "TXN_FEE",
			TransactionType:  "TRANSFER",
			Channel:          "MOBILE",
			Direction:        "IN",
			WindowType:       "TRANSACTION",
			RangeParameterID: 4,
			ParameterID:      ptr(int64(9)),
		},
	}
	to := decimal.RequireFromString("1000")
	details := []codegen.PolicyDetail{
		{ID: 30, PolicyID: 3, RangeTo: &to, ValueType: text(policy.ValuePercentage), BaseParameterID: ptr(int64(8)), Value: decimal.RequireFromString("1000.2500")},
		{ID: 31, PolicyID: 3, RangeFrom: to, ValueType: text(policy.ValueFlat), Value: decimal.RequireFromString("5")},
	}
	store := &PolicyStore{resolverQueries: &fakePolicyQueries{groupRows: rows, details: details}}

	values, err := store.GetPoliciesByGroupID(context.Background(), 42)
	if err != nil {
		t.Fatal(err)
	}
	if len(values) != 1 {
		t.Fatalf("GetPoliciesByGroupID() length = %d, want 1", len(values))
	}
	value := values[0]
	if value.PolicyGroupID != rows[0].PolicyGroupID ||
		value.PolicyTypeID != rows[0].PolicyTypeID ||
		value.PolicyType != rows[0].PolicyType ||
		value.MeasureParameterID != nil ||
		value.RangeParameterID != 4 ||
		value.ParameterID == nil || *value.ParameterID != 9 ||
		value.TransactionType != rows[0].TransactionType ||
		value.Channel != rows[0].Channel ||
		value.Direction != policy.DirectionIn ||
		value.WindowType != policy.WindowTransaction ||
		len(value.Details) != 2 ||
		value.Details[0].ValueType != policy.ValuePercentage ||
		value.Details[0].BaseParameterID == nil || *value.Details[0].BaseParameterID != 8 ||
		value.Details[0].RangeTo == nil || !value.Details[0].RangeTo.Equal(to) ||
		value.Details[0].Operator != "" ||
		!value.Details[0].Value.Equal(details[0].Value) ||
		value.Details[1].ValueType != policy.ValueFlat || value.Details[1].RangeTo != nil {
		t.Fatalf("GetPoliciesByGroupID() value = %#v", value)
	}
}

func TestMapDBErrorUsesHTTPDomainSemantics(t *testing.T) {
	for _, test := range []struct {
		input error
		want  error
	}{
		{pgx.ErrNoRows, core.ErrNotFound},
		{&pgconn.PgError{Code: "23503"}, core.ErrConflict},
		{&pgconn.PgError{Code: "23505"}, core.ErrConflict},
		{&pgconn.PgError{Code: "23514"}, core.ErrBadRequest},
	} {
		if got := mapDBError(test.input); !errors.Is(got, test.want) {
			t.Errorf("mapDBError(%v) = %v, want %v", test.input, got, test.want)
		}
	}
}

func TestAuditFailureRollsBackMutation(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	code := fmt.Sprintf("ROLLBACK_%d", time.Now().UnixNano())

	err = transact(ctx, pool, func(q *codegen.Queries) error {
		policyType, err := q.CreatePolicyType(ctx, codegen.CreatePolicyTypeParams{Code: code, Active: true})
		if err != nil {
			return err
		}
		_, err = q.CreatePolicyAuditLog(ctx, codegen.CreatePolicyAuditLogParams{Entity: entityPolicyType, EntityKey: fmt.Sprint(policyType.ID), Action: string(policy.AuditInsert), NewValue: []byte(`not json`), UpdatedBy: "test"})
		return err
	})
	if err == nil {
		t.Fatal("transaction succeeded, want audit insert failure")
	}

	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM policy_types WHERE code = $1", code).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("policy type count = %d, mutation was not rolled back", count)
	}
}

func TestCustomPolicyDetailsAreWrittenReplacedAndAudited(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := NewPolicyStore(pool)
	wallet := fmt.Sprintf("details-%d", time.Now().UnixNano())
	n := func(value string) *decimal.Decimal { result := decimal.RequireFromString(value); return &result }
	enforced := true
	amount := parameterID(t, pool, "AMOUNT")
	// 100 to 1000: no fee; from 1000: 10% of the amount, at most 500
	created, err := store.CreateCustomPolicy(ctx, wallet, policy.CreateCustomPolicyRequest{
		PolicyFields: policy.PolicyFields{
			PolicyTypeID: policyTypeID(t, pool, "TXN_FEE"), TransactionType: policy.All, Channel: policy.All,
			Direction: policy.DirectionOut, WindowType: policy.WindowTransaction,
			PolicyChange: policy.PolicyChange{IsEnforced: &enforced, RangeParameterID: amount, Details: []policy.DetailRequest{
				{RangeFrom: decimal.RequireFromString("100"), RangeTo: n("1000"), ValueType: policy.ValueFlat, Value: n("0")},
				{RangeFrom: decimal.RequireFromString("1000"), ValueType: policy.ValuePercentage, BaseParameterID: amount, Value: n("10"), Cap: n("500")},
			}},
		},
		UpdatedBy: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(created.Details) != 2 || created.Details[1].Cap == nil || created.Details[1].BaseParameterID == nil || *created.Details[1].BaseParameterID != *amount || created.Details[0].RangeTo == nil {
		t.Fatalf("created = %#v", created)
	}

	effective := created.EffectiveFrom
	updated, err := store.UpdateCustomPolicy(ctx, wallet, created.ID, policy.UpdateCustomPolicyRequest{
		PolicyChange: policy.PolicyChange{IsEnforced: &enforced, RangeParameterID: amount, EffectiveFrom: &effective, Details: []policy.DetailRequest{
			{ValueType: policy.ValueFlat, Value: n("1100")},
		}},
		UpdatedBy: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	read, err := store.GetCustomPolicy(ctx, wallet, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(updated.Details) != 1 || len(read.Details) != 1 || !read.Details[0].Value.Equal(decimal.RequireFromString("1100")) || read.Details[0].RangeTo != nil {
		t.Fatalf("update must replace the details: updated %#v, read %#v", updated.Details, read.Details)
	}

	if err := store.DeleteCustomPolicy(ctx, wallet, created.ID, "test"); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM custom_policy_details WHERE custom_policy_id = $1", created.ID).Scan(&left); err != nil {
		t.Fatal(err)
	}
	// each audit entry records the details: 2 created, 2 -> 1 updated, 1 deleted
	var inserted, before, after, deleted int
	if err := pool.QueryRow(ctx, `SELECT
		  max(jsonb_array_length(new_value->'details')) FILTER (WHERE action = 'INSERT'),
		  max(jsonb_array_length(old_value->'details')) FILTER (WHERE action = 'UPDATE'),
		  max(jsonb_array_length(new_value->'details')) FILTER (WHERE action = 'UPDATE'),
		  max(jsonb_array_length(old_value->'details')) FILTER (WHERE action = 'DELETE')
		FROM policy_audit_logs WHERE entity = $1 AND entity_key = $2`, entityCustomPolicy, fmt.Sprint(created.ID)).Scan(&inserted, &before, &after, &deleted); err != nil {
		t.Fatal(err)
	}
	if left != 0 || inserted != 2 || before != 2 || after != 1 || deleted != 1 {
		t.Fatalf("details left %d; audited details insert %d, update %d -> %d, delete %d", left, inserted, before, after, deleted)
	}
}

func ptr[T any](value T) *T { return &value }
