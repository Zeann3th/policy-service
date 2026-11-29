package parameter

import (
	"context"
	"fmt"
	"slices"

	"github.com/zeann3th/policy-service/internal/core"
	cachecore "github.com/zeann3th/policy-service/internal/core/cache"
)

type service struct {
	store Store
	cache *cachecore.Versioned
}

func NewService(store Store, cache *cachecore.Versioned) Service {
	return &service{store: store, cache: cache}
}

func response(value Parameter) Response {
	return Response{ID: value.ID, Code: value.Code, Description: value.Description, Source: value.Source, Expression: value.Expression, Reported: value.Reported, Active: value.Active, CreatedAt: value.CreatedAt, UpdatedAt: value.UpdatedAt}
}

func (s *service) Create(ctx context.Context, request CreateRequest) (Response, error) {
	code, ok := core.Code(request.Code)
	if !ok {
		return Response{}, core.ErrBadRequest.WithMessage("code must be letters, digits and underscores, starting with a letter")
	}
	request.Code = code
	if !slices.Contains(creatable, request.Source) {
		return Response{}, core.ErrBadRequest.WithMessage(fmt.Sprintf("source must be one of %v", creatable))
	}
	if request.Active == nil {
		active := true
		request.Active = &active
	}
	if request.Reported == nil {
		reported := false
		request.Reported = &reported
	}
	candidate := Parameter{Code: code, Source: request.Source, Expression: request.Expression, Active: *request.Active}
	if err := s.check(ctx, candidate); err != nil {
		return Response{}, err
	}
	value, err := s.store.Create(ctx, request)
	if err == nil {
		s.cache.Invalidate(ctx, cachecore.NamespaceParameters, cachecore.NamespacePolicyConfig)
	}
	return response(value), err
}

func (s *service) Get(ctx context.Context, id int64) (Response, error) {
	key := s.cache.Key(ctx, cachecore.NamespaceParameters, "item", id)
	return cachecore.Fetch(ctx, s.cache, key, func() (Response, error) {
		value, err := s.store.Get(ctx, id)
		return response(value), err
	})
}

func (s *service) List(ctx context.Context, request core.PageRequest) (core.Page[Response], error) {
	page, limit, offset := request.Values()
	key := s.cache.Key(ctx, cachecore.NamespaceParameters, "list", page, limit)
	return cachecore.Fetch(ctx, s.cache, key, func() (core.Page[Response], error) {
		values, total, err := s.store.List(ctx, limit, offset)
		return core.MapPage(values, page, limit, total, response), err
	})
}

// Update changes a parameter; its code and source stay. A new expression
// is checked as on create.
func (s *service) Update(ctx context.Context, id int64, request UpdateRequest) (Response, error) {
	if request.Active == nil || request.Reported == nil {
		return Response{}, core.ErrBadRequest.WithMessage("active and reported are required")
	}
	current, err := s.store.Get(ctx, id)
	if err != nil {
		return Response{}, err
	}
	current.Expression, current.Active = request.Expression, *request.Active
	if err := s.check(ctx, current); err != nil {
		return Response{}, err
	}
	value, err := s.store.Update(ctx, id, request)
	if err == nil {
		s.cache.Invalidate(ctx, cachecore.NamespaceParameters, cachecore.NamespacePolicyConfig)
	}
	return response(value), err
}

func (s *service) Delete(ctx context.Context, id int64, request core.ActorRequest) error {
	err := s.store.Delete(ctx, id, request.UpdatedBy)
	if err == nil {
		s.cache.Invalidate(ctx, cachecore.NamespaceParameters, cachecore.NamespacePolicyConfig)
	}
	return err
}

func (s *service) Catalog(ctx context.Context) (Catalog, error) {
	key := s.cache.Key(ctx, cachecore.NamespaceParameters, "catalog")
	values, err := cachecore.Fetch(ctx, s.cache, key, func() ([]Parameter, error) {
		values, err := s.store.ListAll(ctx)
		active := slices.DeleteFunc(values, func(value Parameter) bool { return !value.Active })
		return active, err
	})
	if err != nil {
		return Catalog{}, err
	}
	return NewCatalog(values)
}

func (s *service) CheckPolicy(ctx context.Context, policyID int64, dependencies []Dependency) error {
	catalog, err := s.Catalog(ctx)
	if err != nil {
		return err
	}
	others, err := s.store.ListPolicyDependencies(ctx, policyID)
	if err != nil {
		return err
	}
	if _, err := catalog.Order(append(others, dependencies...)); err != nil {
		return core.ErrBadRequest.WithMessage(err.Error())
	}
	return nil
}

// check validates a parameter as it will be: an expression for EXPR only,
// and the active catalog with it still computable: every expression reads
// active parameters (so an inactive one is read by none), and there is no
// cycle through the catalog and the policies.
func (s *service) check(ctx context.Context, candidate Parameter) error {
	if (candidate.Source == SourceExpr) != (candidate.Expression != nil) {
		return core.ErrBadRequest.WithMessage("expression is required for EXPR parameters and absent otherwise")
	}
	values, err := s.store.ListAll(ctx)
	if err != nil {
		return err
	}
	values = slices.DeleteFunc(values, func(value Parameter) bool { return !value.Active || value.Code == candidate.Code })
	if candidate.ID == 0 {
		candidate.ID = -1 // not stored yet
	}
	if candidate.Active {
		values = append(values, candidate)
	}
	catalog, err := NewCatalog(values)
	if err != nil {
		return core.ErrBadRequest.WithMessage(err.Error())
	}
	dependencies, err := s.store.ListPolicyDependencies(ctx, 0)
	if err != nil {
		return err
	}
	if _, err := catalog.Order(dependencies); err != nil {
		return core.ErrBadRequest.WithMessage(err.Error())
	}
	return nil
}
