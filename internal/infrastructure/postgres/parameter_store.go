package postgres

import (
	"context"
	"strconv"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/zeann3th/policy-service/internal/core/parameter"
	"github.com/zeann3th/policy-service/internal/core/policy"
	codegen "github.com/zeann3th/policy-service/internal/infrastructure/postgres/codegen"
)

// ParameterStore implements parameter.Store: the parameters catalog and
// what parameters depend on through policies.
type ParameterStore struct {
	db      *pgxpool.Pool
	queries *codegen.Queries
}

func NewParameterStore(db *pgxpool.Pool) *ParameterStore {
	return &ParameterStore{db: db, queries: codegen.New(db)}
}

func toParameter(v codegen.Parameter) parameter.Parameter {
	return parameter.Parameter{ID: v.ID, Code: v.Code, Description: v.Description, Source: parameter.Source(v.Source), Expression: v.Expression, Reported: v.Reported, Active: v.Active, CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt}
}

func (s *ParameterStore) Create(ctx context.Context, c parameter.CreateRequest) (out parameter.Parameter, err error) {
	err = transact(ctx, s.db, func(q *codegen.Queries) error {
		v, e := q.CreateParameter(ctx, codegen.CreateParameterParams{Code: c.Code, Description: c.Description, Source: string(c.Source), Expression: c.Expression, Reported: *c.Reported, Active: *c.Active})
		if e != nil {
			return e
		}
		out = toParameter(v)
		return audit(ctx, q, entityParameter, strconv.FormatInt(v.ID, 10), policy.AuditInsert, nil, v, c.UpdatedBy)
	})
	return
}

func (s *ParameterStore) Get(ctx context.Context, id int64) (parameter.Parameter, error) {
	v, e := s.queries.GetParameterByID(ctx, id)
	return toParameter(v), mapDBError(e)
}

func (s *ParameterStore) List(ctx context.Context, l, o int32) ([]parameter.Parameter, int64, error) {
	vs, e := s.queries.ListParameters(ctx, codegen.ListParametersParams{PageLimit: l, PageOffset: o})
	if e != nil {
		return nil, 0, e
	}
	total, e := s.queries.CountParameters(ctx)
	out := make([]parameter.Parameter, len(vs))
	for i, v := range vs {
		out[i] = toParameter(v)
	}
	return out, total, e
}

func (s *ParameterStore) ListAll(ctx context.Context) ([]parameter.Parameter, error) {
	vs, e := s.queries.ListAllParameters(ctx)
	out := make([]parameter.Parameter, len(vs))
	for i, v := range vs {
		out[i] = toParameter(v)
	}
	return out, e
}

func (s *ParameterStore) Update(ctx context.Context, id int64, c parameter.UpdateRequest) (out parameter.Parameter, err error) {
	err = transact(ctx, s.db, func(q *codegen.Queries) error {
		old, e := q.GetParameterByIDForUpdate(ctx, id)
		if e != nil {
			return e
		}
		v, e := q.UpdateParameter(ctx, codegen.UpdateParameterParams{ID: id, Description: c.Description, Expression: c.Expression, Reported: *c.Reported, Active: *c.Active})
		if e != nil {
			return e
		}
		out = toParameter(v)
		return audit(ctx, q, entityParameter, strconv.FormatInt(id, 10), policy.AuditUpdate, old, v, c.UpdatedBy)
	})
	return
}

func (s *ParameterStore) Delete(ctx context.Context, id int64, actor string) error {
	return transact(ctx, s.db, func(q *codegen.Queries) error {
		v, e := q.DeleteParameter(ctx, id)
		if e != nil {
			return e
		}
		return audit(ctx, q, entityParameter, strconv.FormatInt(id, 10), policy.AuditDelete, v, nil, actor)
	})
}

func (s *ParameterStore) ListPolicyDependencies(ctx context.Context, excludePolicyID int64) ([]parameter.Dependency, error) {
	rows, err := s.queries.ListPolicyDependencies(ctx, excludePolicyID)
	if err != nil {
		return nil, err
	}
	out := make([]parameter.Dependency, 0, len(rows))
	for _, row := range rows {
		if row.ParameterID != nil {
			out = append(out, parameter.Dependency{Parameter: *row.ParameterID, Input: row.InputID})
		}
	}
	return out, nil
}

var _ parameter.Store = (*ParameterStore)(nil)
