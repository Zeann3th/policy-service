package postgres

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/zeann3th/policy-service/internal/core"
	"github.com/zeann3th/policy-service/internal/core/policy"
	codegen "github.com/zeann3th/policy-service/internal/infrastructure/postgres/codegen"
)

// PolicyStore implements policy.PolicyStore: resolving a wallet's
// policies, the catalog reads policies are validated against, and system
// and custom policies with their details.
type PolicyStore struct {
	db              *pgxpool.Pool
	resolverQueries policyQueries
	queries         *codegen.Queries
}

type policyQueries interface {
	GetPolicyGroupID(context.Context, codegen.GetPolicyGroupIDParams) (int64, error)
	GetPoliciesByGroupID(context.Context, int64) ([]codegen.GetPoliciesByGroupIDRow, error)
	GetNextPolicyStart(context.Context, int64) (time.Time, error)
	GetActiveCustomPolicies(context.Context, string) ([]codegen.GetActiveCustomPoliciesRow, error)
	ListPolicyDetails(context.Context, []int64) ([]codegen.PolicyDetail, error)
	ListCustomPolicyDetails(context.Context, []int64) ([]codegen.CustomPolicyDetail, error)
}

func NewPolicyStore(db *pgxpool.Pool) *PolicyStore {
	return &PolicyStore{db: db, resolverQueries: codegen.New(db), queries: codegen.New(db)}
}

// policyAudit is what the audit log records of a policy: its row and its
// details.
type policyAudit struct {
	codegen.Policy
	Details []codegen.PolicyDetail `json:"details"`
}

type customPolicyAudit struct {
	codegen.CustomPolicy
	Details []codegen.CustomPolicyDetail `json:"details"`
}

func (s *PolicyStore) GetGroupID(
	ctx context.Context,
	walletType string,
	currency string,
	tier string,
) (int64, error) {
	groupID, err := s.resolverQueries.GetPolicyGroupID(ctx, codegen.GetPolicyGroupIDParams{
		WalletType: walletType,
		Currency:   currency,
		Tier:       tier,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, core.ErrNotFound.WithCause(err)
	}
	return groupID, err
}

func (s *PolicyStore) GetActiveCustomPolicies(ctx context.Context, walletID string) ([]policy.CustomPolicy, error) {
	rows, err := s.resolverQueries.GetActiveCustomPolicies(ctx, walletID)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	values := make([]policy.CustomPolicy, len(rows))
	ids := make([]int64, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
		values[i] = policy.CustomPolicy{
			ID:                 row.ID,
			WalletID:           row.WalletID,
			PolicyTypeID:       row.PolicyTypeID,
			PolicyType:         row.PolicyType,
			Kind:               policy.Kind(row.Kind),
			ParameterID:        row.ParameterID,
			TransactionType:    row.TransactionType,
			Channel:            row.Channel,
			Direction:          policy.Direction(row.Direction),
			WindowType:         policy.WindowType(row.WindowType),
			MeasureParameterID: row.MeasureParameterID,
			RangeParameterID:   row.RangeParameterID,
			IsEnforced:         row.IsEnforced,
			EffectiveFrom:      row.EffectiveFrom,
			EffectiveTo:        row.EffectiveTo,
			Reason:             row.Reason,
			CreatedBy:          row.CreatedBy,
			CreatedAt:          row.CreatedAt,
			UpdatedAt:          row.UpdatedAt,
		}
	}
	details, err := s.resolverQueries.ListCustomPolicyDetails(ctx, ids)
	if err != nil {
		return nil, err
	}
	grouped := groupDetails(details, customDetailPolicy)
	for i := range values {
		values[i].Details = toCustomDetails(grouped[values[i].ID])
	}
	return values, nil
}

func (s *PolicyStore) GetPoliciesByGroupID(ctx context.Context, groupID int64) ([]policy.Policy, error) {
	rows, err := s.resolverQueries.GetPoliciesByGroupID(ctx, groupID)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	values := toPolicies(rows)
	ids := make([]int64, len(values))
	for i, value := range values {
		ids[i] = value.ID
	}
	details, err := s.resolverQueries.ListPolicyDetails(ctx, ids)
	if err != nil {
		return nil, err
	}
	grouped := groupDetails(details, detailPolicy)
	for i := range values {
		values[i].Details = toDetails(grouped[values[i].ID])
	}
	return values, nil
}

func (s *PolicyStore) GetNextPolicyStart(ctx context.Context, groupID int64) (*time.Time, error) {
	value, err := s.resolverQueries.GetNextPolicyStart(ctx, groupID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &value, nil
}

func (s *PolicyStore) GetType(ctx context.Context, id int64) (policy.PolicyType, error) {
	v, e := s.queries.GetPolicyTypeByID(ctx, id)
	return toPolicyType(v), mapDBError(e)
}

func toPolicies(rows []codegen.GetPoliciesByGroupIDRow) []policy.Policy {
	values := make([]policy.Policy, len(rows))
	for i, row := range rows {
		values[i] = policy.Policy{
			ID:                 row.ID,
			PolicyGroupID:      row.PolicyGroupID,
			PolicyTypeID:       row.PolicyTypeID,
			PolicyType:         row.PolicyType,
			Kind:               policy.Kind(row.Kind),
			ParameterID:        row.ParameterID,
			TransactionType:    row.TransactionType,
			Channel:            row.Channel,
			Direction:          policy.Direction(row.Direction),
			WindowType:         policy.WindowType(row.WindowType),
			MeasureParameterID: row.MeasureParameterID,
			RangeParameterID:   row.RangeParameterID,
			IsEnforced:         row.IsEnforced,
			EffectiveFrom:      row.EffectiveFrom,
			EffectiveTo:        row.EffectiveTo,
			CreatedAt:          row.CreatedAt,
			UpdatedAt:          row.UpdatedAt,
		}
	}
	return values
}

func toPolicy(v codegen.Policy, details []codegen.PolicyDetail) policy.Policy {
	return policy.Policy{ID: v.ID, PolicyGroupID: v.PolicyGroupID, PolicyTypeID: v.PolicyTypeID, TransactionType: v.TransactionType, Channel: v.Channel, Direction: policy.Direction(v.Direction), WindowType: policy.WindowType(v.WindowType), IsEnforced: v.IsEnforced, MeasureParameterID: v.MeasureParameterID, RangeParameterID: v.RangeParameterID, Details: toDetails(details), EffectiveFrom: v.EffectiveFrom, EffectiveTo: v.EffectiveTo, CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt}
}

func toCustomPolicy(v codegen.CustomPolicy, details []codegen.CustomPolicyDetail) policy.CustomPolicy {
	return policy.CustomPolicy{ID: v.ID, WalletID: v.WalletID, PolicyTypeID: v.PolicyTypeID, TransactionType: v.TransactionType, Channel: v.Channel, Direction: policy.Direction(v.Direction), WindowType: policy.WindowType(v.WindowType), IsEnforced: v.IsEnforced, MeasureParameterID: v.MeasureParameterID, RangeParameterID: v.RangeParameterID, Details: toCustomDetails(details), EffectiveFrom: v.EffectiveFrom, EffectiveTo: v.EffectiveTo, Reason: v.Reason, CreatedBy: v.CreatedBy, CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt}
}

func toDetails(rows []codegen.PolicyDetail) []policy.Detail {
	values := make([]policy.Detail, len(rows))
	for i, v := range rows {
		values[i] = policy.Detail{ID: v.ID, RangeFrom: v.RangeFrom, RangeTo: v.RangeTo, ValueType: fromText[policy.ValueType](v.ValueType), BaseParameterID: v.BaseParameterID, Operator: fromText[policy.Operator](v.Operator), Value: v.Value, Cap: v.Cap}
	}
	return values
}

func toCustomDetails(rows []codegen.CustomPolicyDetail) []policy.Detail {
	values := make([]policy.Detail, len(rows))
	for i, v := range rows {
		values[i] = policy.Detail{ID: v.ID, RangeFrom: v.RangeFrom, RangeTo: v.RangeTo, ValueType: fromText[policy.ValueType](v.ValueType), BaseParameterID: v.BaseParameterID, Operator: fromText[policy.Operator](v.Operator), Value: v.Value, Cap: v.Cap}
	}
	return values
}

// groupDetails groups detail rows (in range order) by the policy they
// belong to.
func groupDetails[T any](rows []T, policyID func(T) int64) map[int64][]T {
	grouped := make(map[int64][]T)
	for _, row := range rows {
		grouped[policyID(row)] = append(grouped[policyID(row)], row)
	}
	return grouped
}

func detailPolicy(row codegen.PolicyDetail) int64 { return row.PolicyID }

func customDetailPolicy(row codegen.CustomPolicyDetail) int64 { return row.CustomPolicyID }

// createDetails writes a policy's details in the transaction of q.
func createDetails(ctx context.Context, q *codegen.Queries, policyID int64, details []policy.DetailRequest) ([]codegen.PolicyDetail, error) {
	rows := make([]codegen.PolicyDetail, len(details))
	for i, d := range details {
		row, err := q.CreatePolicyDetail(ctx, codegen.CreatePolicyDetailParams{PolicyID: policyID, RangeFrom: d.RangeFrom, RangeTo: d.RangeTo, ValueType: text(d.ValueType), BaseParameterID: d.BaseParameterID, Operator: text(d.Operator), Value: *d.Value, Cap: d.Cap})
		if err != nil {
			return nil, err
		}
		rows[i] = row
	}
	return rows, nil
}

func createCustomDetails(ctx context.Context, q *codegen.Queries, policyID int64, details []policy.DetailRequest) ([]codegen.CustomPolicyDetail, error) {
	rows := make([]codegen.CustomPolicyDetail, len(details))
	for i, d := range details {
		row, err := q.CreateCustomPolicyDetail(ctx, codegen.CreateCustomPolicyDetailParams{CustomPolicyID: policyID, RangeFrom: d.RangeFrom, RangeTo: d.RangeTo, ValueType: text(d.ValueType), BaseParameterID: d.BaseParameterID, Operator: text(d.Operator), Value: *d.Value, Cap: d.Cap})
		if err != nil {
			return nil, err
		}
		rows[i] = row
	}
	return rows, nil
}

func (s *PolicyStore) CreatePolicy(ctx context.Context, g int64, c policy.CreatePolicyRequest) (out policy.Policy, err error) {
	err = transact(ctx, s.db, func(q *codegen.Queries) error {
		v, e := q.CreatePolicy(ctx, codegen.CreatePolicyParams{PolicyGroupID: g, PolicyTypeID: c.PolicyTypeID, TransactionType: c.TransactionType, Channel: c.Channel, Direction: string(c.Direction), WindowType: string(c.WindowType), IsEnforced: *c.IsEnforced, MeasureParameterID: c.MeasureParameterID, RangeParameterID: *c.RangeParameterID, EffectiveFrom: c.EffectiveFrom, EffectiveTo: c.EffectiveTo})
		if e != nil {
			return e
		}
		details, e := createDetails(ctx, q, v.ID, c.Details)
		if e != nil {
			return e
		}
		out = toPolicy(v, details)
		return audit(ctx, q, entityPolicy, strconv.FormatInt(v.ID, 10), policy.AuditInsert, nil, policyAudit{v, details}, c.UpdatedBy)
	})
	return
}

func (s *PolicyStore) GetPolicy(ctx context.Context, g, id int64) (policy.Policy, error) {
	v, e := s.queries.GetPolicyByID(ctx, codegen.GetPolicyByIDParams{PolicyGroupID: g, ID: id})
	if e != nil {
		return policy.Policy{}, mapDBError(e)
	}
	details, e := s.queries.ListPolicyDetails(ctx, []int64{id})
	return toPolicy(v, details), e
}

func (s *PolicyStore) ListPolicies(ctx context.Context, g int64, l, o int32) ([]policy.Policy, int64, error) {
	vs, e := s.queries.ListPolicies(ctx, codegen.ListPoliciesParams{PolicyGroupID: g, PageLimit: l, PageOffset: o})
	if e != nil {
		return nil, 0, e
	}
	ids := make([]int64, len(vs))
	for i, v := range vs {
		ids[i] = v.ID
	}
	details, e := s.queries.ListPolicyDetails(ctx, ids)
	if e != nil {
		return nil, 0, e
	}
	grouped := groupDetails(details, detailPolicy)
	total, e := s.queries.CountPolicies(ctx, g)
	out := make([]policy.Policy, len(vs))
	for i, v := range vs {
		out[i] = toPolicy(v, grouped[v.ID])
	}
	return out, total, e
}

// UpdatePolicy changes the policy row and replaces its details.
func (s *PolicyStore) UpdatePolicy(ctx context.Context, g, id int64, c policy.UpdatePolicyRequest) (out policy.Policy, err error) {
	err = transact(ctx, s.db, func(q *codegen.Queries) error {
		old, e := q.GetPolicyByIDForUpdate(ctx, codegen.GetPolicyByIDForUpdateParams{PolicyGroupID: g, ID: id})
		if e != nil {
			return e
		}
		oldDetails, e := q.DeletePolicyDetails(ctx, id)
		if e != nil {
			return e
		}
		v, e := q.UpdatePolicy(ctx, codegen.UpdatePolicyParams{PolicyGroupID: g, ID: id, IsEnforced: *c.IsEnforced, RangeParameterID: *c.RangeParameterID, EffectiveFrom: *c.EffectiveFrom, EffectiveTo: c.EffectiveTo})
		if e != nil {
			return e
		}
		details, e := createDetails(ctx, q, id, c.Details)
		if e != nil {
			return e
		}
		out = toPolicy(v, details)
		return audit(ctx, q, entityPolicy, strconv.FormatInt(id, 10), policy.AuditUpdate, policyAudit{old, oldDetails}, policyAudit{v, details}, c.UpdatedBy)
	})
	return
}

// DeletePolicy deletes the policy; its details go with it (ON DELETE
// CASCADE) and are recorded in the audit log.
func (s *PolicyStore) DeletePolicy(ctx context.Context, g, id int64, actor string) error {
	return transact(ctx, s.db, func(q *codegen.Queries) error {
		details, e := q.ListPolicyDetails(ctx, []int64{id})
		if e != nil {
			return e
		}
		v, e := q.DeletePolicy(ctx, codegen.DeletePolicyParams{PolicyGroupID: g, ID: id})
		if e != nil {
			return e
		}
		return audit(ctx, q, entityPolicy, strconv.FormatInt(id, 10), policy.AuditDelete, policyAudit{v, details}, nil, actor)
	})
}

func (s *PolicyStore) CreateCustomPolicy(ctx context.Context, w string, c policy.CreateCustomPolicyRequest) (out policy.CustomPolicy, err error) {
	err = transact(ctx, s.db, func(q *codegen.Queries) error {
		v, e := q.CreateCustomPolicy(ctx, codegen.CreateCustomPolicyParams{WalletID: w, PolicyTypeID: c.PolicyTypeID, TransactionType: c.TransactionType, Channel: c.Channel, Direction: string(c.Direction), WindowType: string(c.WindowType), IsEnforced: *c.IsEnforced, MeasureParameterID: c.MeasureParameterID, RangeParameterID: *c.RangeParameterID, EffectiveFrom: c.EffectiveFrom, EffectiveTo: c.EffectiveTo, Reason: c.Reason, CreatedBy: c.UpdatedBy})
		if e != nil {
			return e
		}
		details, e := createCustomDetails(ctx, q, v.ID, c.Details)
		if e != nil {
			return e
		}
		out = toCustomPolicy(v, details)
		return audit(ctx, q, entityCustomPolicy, strconv.FormatInt(v.ID, 10), policy.AuditInsert, nil, customPolicyAudit{v, details}, c.UpdatedBy)
	})
	return
}

func (s *PolicyStore) GetCustomPolicy(ctx context.Context, w string, id int64) (policy.CustomPolicy, error) {
	v, e := s.queries.GetCustomPolicyByID(ctx, codegen.GetCustomPolicyByIDParams{WalletID: w, ID: id})
	if e != nil {
		return policy.CustomPolicy{}, mapDBError(e)
	}
	details, e := s.queries.ListCustomPolicyDetails(ctx, []int64{id})
	return toCustomPolicy(v, details), e
}

func (s *PolicyStore) ListCustomPolicies(ctx context.Context, w string, l, o int32) ([]policy.CustomPolicy, int64, error) {
	vs, e := s.queries.ListCustomPolicies(ctx, codegen.ListCustomPoliciesParams{WalletID: w, PageLimit: l, PageOffset: o})
	if e != nil {
		return nil, 0, e
	}
	ids := make([]int64, len(vs))
	for i, v := range vs {
		ids[i] = v.ID
	}
	details, e := s.queries.ListCustomPolicyDetails(ctx, ids)
	if e != nil {
		return nil, 0, e
	}
	grouped := groupDetails(details, customDetailPolicy)
	total, e := s.queries.CountCustomPolicies(ctx, w)
	out := make([]policy.CustomPolicy, len(vs))
	for i, v := range vs {
		out[i] = toCustomPolicy(v, grouped[v.ID])
	}
	return out, total, e
}

// UpdateCustomPolicy changes the custom policy row and replaces its details.
func (s *PolicyStore) UpdateCustomPolicy(ctx context.Context, w string, id int64, c policy.UpdateCustomPolicyRequest) (out policy.CustomPolicy, err error) {
	err = transact(ctx, s.db, func(q *codegen.Queries) error {
		old, e := q.GetCustomPolicyByIDForUpdate(ctx, codegen.GetCustomPolicyByIDForUpdateParams{WalletID: w, ID: id})
		if e != nil {
			return e
		}
		oldDetails, e := q.DeleteCustomPolicyDetails(ctx, id)
		if e != nil {
			return e
		}
		v, e := q.UpdateCustomPolicy(ctx, codegen.UpdateCustomPolicyParams{WalletID: w, ID: id, IsEnforced: *c.IsEnforced, RangeParameterID: *c.RangeParameterID, EffectiveFrom: *c.EffectiveFrom, EffectiveTo: c.EffectiveTo, Reason: c.Reason})
		if e != nil {
			return e
		}
		details, e := createCustomDetails(ctx, q, id, c.Details)
		if e != nil {
			return e
		}
		out = toCustomPolicy(v, details)
		return audit(ctx, q, entityCustomPolicy, strconv.FormatInt(id, 10), policy.AuditUpdate, customPolicyAudit{old, oldDetails}, customPolicyAudit{v, details}, c.UpdatedBy)
	})
	return
}

// DeleteCustomPolicy deletes the custom policy with its details, as
// DeletePolicy.
func (s *PolicyStore) DeleteCustomPolicy(ctx context.Context, w string, id int64, actor string) error {
	return transact(ctx, s.db, func(q *codegen.Queries) error {
		details, e := q.ListCustomPolicyDetails(ctx, []int64{id})
		if e != nil {
			return e
		}
		v, e := q.DeleteCustomPolicy(ctx, codegen.DeleteCustomPolicyParams{WalletID: w, ID: id})
		if e != nil {
			return e
		}
		return audit(ctx, q, entityCustomPolicy, strconv.FormatInt(id, 10), policy.AuditDelete, customPolicyAudit{v, details}, nil, actor)
	})
}

var _ policy.PolicyStore = (*PolicyStore)(nil)
