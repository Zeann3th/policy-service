package policy

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/zeann3th/policy-service/internal/core"
	cachecore "github.com/zeann3th/policy-service/internal/core/cache"
	"github.com/zeann3th/policy-service/internal/core/parameter"
)

type Service interface {
	GetConfig(context.Context, GetConfigRequest) (GetConfigResponse, error)
	CreatePolicy(context.Context, int64, CreatePolicyRequest) (PolicyResponse, error)
	GetPolicy(context.Context, int64, int64) (PolicyResponse, error)
	ListPolicies(context.Context, int64, core.PageRequest) (core.Page[PolicyResponse], error)
	UpdatePolicy(context.Context, int64, int64, UpdatePolicyRequest) (PolicyResponse, error)
	DeletePolicy(context.Context, int64, int64, core.ActorRequest) error
	CreateCustomPolicy(context.Context, string, CreateCustomPolicyRequest) (CustomPolicyResponse, error)
	GetCustomPolicy(context.Context, string, int64) (CustomPolicyResponse, error)
	ListCustomPolicies(context.Context, string, core.PageRequest) (core.Page[CustomPolicyResponse], error)
	UpdateCustomPolicy(context.Context, string, int64, UpdateCustomPolicyRequest) (CustomPolicyResponse, error)
	DeleteCustomPolicy(context.Context, string, int64, core.ActorRequest) error
	Resolve(context.Context, ResolveRequest) ([]Policy, error)
}

type service struct {
	store      PolicyStore
	rules      Rules
	parameters parameter.Service
	cache      *cachecore.Versioned
}

func NewService(store PolicyStore, rules Rules, parameters parameter.Service, cache *cachecore.Versioned) Service {
	return &service{store: store, rules: rules, parameters: parameters, cache: cache}
}

func policyResponse(value Policy) PolicyResponse {
	if value.WindowType == "" {
		value.WindowType = WindowTransaction
	}
	return PolicyResponse{
		ID:                 value.ID,
		PolicyGroupID:      value.PolicyGroupID,
		PolicyTypeID:       value.PolicyTypeID,
		TransactionType:    value.TransactionType,
		Channel:            value.Channel,
		Direction:          value.Direction,
		WindowType:         value.WindowType,
		IsEnforced:         value.IsEnforced,
		MeasureParameterID: value.MeasureParameterID,
		RangeParameterID:   value.RangeParameterID,
		Details:            detailResponses(value.Details),
		EffectiveFrom:      value.EffectiveFrom,
		EffectiveTo:        value.EffectiveTo,
		CreatedAt:          value.CreatedAt,
		UpdatedAt:          value.UpdatedAt,
	}
}

func customPolicyResponse(value CustomPolicy) CustomPolicyResponse {
	if value.WindowType == "" {
		value.WindowType = WindowTransaction
	}
	return CustomPolicyResponse{
		ID:                 value.ID,
		WalletID:           value.WalletID,
		PolicyTypeID:       value.PolicyTypeID,
		TransactionType:    value.TransactionType,
		Channel:            value.Channel,
		Direction:          value.Direction,
		WindowType:         value.WindowType,
		IsEnforced:         value.IsEnforced,
		MeasureParameterID: value.MeasureParameterID,
		RangeParameterID:   value.RangeParameterID,
		Details:            detailResponses(value.Details),
		EffectiveFrom:      value.EffectiveFrom,
		EffectiveTo:        value.EffectiveTo,
		Reason:             value.Reason,
		CreatedBy:          value.CreatedBy,
		CreatedAt:          value.CreatedAt,
		UpdatedAt:          value.UpdatedAt,
	}
}

func detailResponses(values []Detail) []DetailResponse {
	result := make([]DetailResponse, len(values))
	for i, value := range values {
		result[i] = DetailResponse{ID: value.ID, RangeFrom: value.RangeFrom, RangeTo: value.RangeTo, ValueType: value.ValueType, BaseParameterID: value.BaseParameterID, Operator: value.Operator, Value: value.Value, Cap: value.Cap}
	}
	return result
}

func (s *service) GetConfig(ctx context.Context, request GetConfigRequest) (GetConfigResponse, error) {
	policies, err := s.getSystemPolicies(ctx, request)
	if err != nil {
		return GetConfigResponse{}, err
	}
	customPolicies, err := s.store.GetActiveCustomPolicies(ctx, request.WalletID)
	if err != nil {
		return GetConfigResponse{}, fmt.Errorf("get active custom policies: %w", err)
	}
	policies = mergePolicies(policies, customPolicies)
	policies = filterPoliciesByTransactionType(policies, request.TransactionType)
	catalog, err := s.parameters.Catalog(ctx)
	if err != nil {
		return GetConfigResponse{}, err
	}

	response := GetConfigResponse{Rules: make([]Rule, len(policies))}
	for i, value := range policies {
		details := make([]RuleDetail, len(value.Details))
		for j, detail := range value.Details {
			details[j] = RuleDetail{RangeFrom: detail.RangeFrom, RangeTo: detail.RangeTo, ValueType: detail.ValueType, Base: catalog.Code(detail.BaseParameterID), Operator: detail.Operator, Value: detail.Value, Cap: detail.Cap}
		}
		response.Rules[i] = Rule{
			PolicyType:      value.PolicyType,
			Kind:            value.Kind,
			Parameter:       catalog.Code(value.ParameterID),
			TransactionType: value.TransactionType,
			Channel:         value.Channel,
			Direction:       value.Direction,
			WindowType:      value.WindowType,
			Measure:         catalog.Code(value.MeasureParameterID),
			RangeParameter:  catalog.Code(&value.RangeParameterID),
			Details:         details,
			Source:          value.Source,
		}
	}
	return response, nil
}

// Resolve returns the effective policies (system merged with the wallet's
// custom overrides) that cover one side of a transaction.
// A wallet without a policy group gets only its custom policies.
func (s *service) Resolve(ctx context.Context, request ResolveRequest) ([]Policy, error) {
	systemPolicies, err := s.getSystemPolicies(ctx, GetConfigRequest{WalletType: request.WalletType, Currency: request.Currency, Tier: request.Tier})
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return nil, err
	}
	customPolicies, err := s.store.GetActiveCustomPolicies(ctx, request.WalletID)
	if err != nil {
		return nil, fmt.Errorf("get active custom policies: %w", err)
	}
	matched := make([]Policy, 0)
	for _, value := range mergePolicies(systemPolicies, customPolicies) {
		if value.Matches(request.TransactionType, request.Channel, request.Direction) {
			matched = append(matched, value)
		}
	}
	return matched, nil
}

// getSystemPolicies returns the group's policies effective now. The cached
// list expires at its next effective boundary, so a policy starting or ending
// while it is cached still takes effect on time.
func (s *service) getSystemPolicies(ctx context.Context, request GetConfigRequest) ([]Policy, error) {
	key := s.cache.Key(ctx, cachecore.NamespacePolicyConfig, request.WalletType, request.Currency, request.Tier)
	if cached, ok := cachecore.Read[[]Policy](ctx, s.cache, key); ok {
		return cached, nil
	}
	groupID, err := s.store.GetGroupID(ctx, request.WalletType, request.Currency, request.Tier)
	if err != nil {
		return nil, fmt.Errorf("get policy group: %w", err)
	}
	policies, err := s.store.GetPoliciesByGroupID(ctx, groupID)
	if err != nil {
		return nil, fmt.Errorf("get policies: %w", err)
	}
	nextStart, err := s.store.GetNextPolicyStart(ctx, groupID)
	if err != nil {
		return nil, fmt.Errorf("get next policy start: %w", err)
	}
	if ttl := cacheTTL(policies, nextStart, time.Now()); ttl > 0 {
		cachecore.WriteTTL(ctx, s.cache, key, policies, ttl)
	}
	return policies, nil
}

// cacheTTL bounds the cache TTL by the next effective boundary: the next
// policy start or the earliest end among the effective policies.
func cacheTTL(policies []Policy, nextStart *time.Time, now time.Time) time.Duration {
	boundary := now.Add(cachecore.TTL)
	if nextStart != nil && nextStart.Before(boundary) {
		boundary = *nextStart
	}
	for _, value := range policies {
		if value.EffectiveTo != nil && value.EffectiveTo.Before(boundary) {
			boundary = *value.EffectiveTo
		}
	}
	return boundary.Sub(now)
}

func filterPoliciesByTransactionType(values []Policy, transactionType string) []Policy {
	if transactionType == "" {
		return values
	}
	filtered := make([]Policy, 0, len(values))
	for _, value := range values {
		if value.TransactionType == All || value.TransactionType == transactionType {
			filtered = append(filtered, value)
		}
	}
	return filtered
}

func mergePolicies(systemPolicies []Policy, customPolicies []CustomPolicy) []Policy {
	values := append([]Policy(nil), systemPolicies...)
	indexes := make(map[PolicyKey]int, len(values))
	for i, value := range values {
		values[i].Source = SourceSystem
		indexes[value.Key()] = i
	}
	for _, customPolicy := range customPolicies {
		value := Policy{
			ID:                 customPolicy.ID,
			PolicyTypeID:       customPolicy.PolicyTypeID,
			PolicyType:         customPolicy.PolicyType,
			Kind:               customPolicy.Kind,
			ParameterID:        customPolicy.ParameterID,
			TransactionType:    customPolicy.TransactionType,
			Channel:            customPolicy.Channel,
			Direction:          customPolicy.Direction,
			WindowType:         customPolicy.WindowType,
			MeasureParameterID: customPolicy.MeasureParameterID,
			RangeParameterID:   customPolicy.RangeParameterID,
			Details:            customPolicy.Details,
			IsEnforced:         customPolicy.IsEnforced,
			Source:             SourceCustom,
		}
		if index, ok := indexes[customPolicy.Key()]; ok {
			values[index] = value
			continue
		}
		indexes[customPolicy.Key()] = len(values)
		values = append(values, value)
	}
	return values
}

func defaults(transactionType, channel string) (string, string) {
	if transactionType == "" {
		transactionType = All
	}
	if channel == "" {
		channel = All
	}
	return transactionType, channel
}

func defaultDirection(direction Direction) Direction {
	if direction == "" {
		return DirectionAll
	}
	return direction
}

func (s *service) CreatePolicy(ctx context.Context, groupID int64, request CreatePolicyRequest) (PolicyResponse, error) {
	if err := s.prepareNew(ctx, &request.PolicyFields); err != nil {
		return PolicyResponse{}, err
	}
	value, err := s.store.CreatePolicy(ctx, groupID, request)
	if err == nil {
		s.cache.Invalidate(ctx, cachecore.NamespacePolicies, cachecore.NamespacePolicyConfig)
	}
	return policyResponse(value), err
}

func (s *service) GetPolicy(ctx context.Context, groupID, id int64) (PolicyResponse, error) {
	key := s.cache.Key(ctx, cachecore.NamespacePolicies, "item", groupID, id)
	return cachecore.Fetch(ctx, s.cache, key, func() (PolicyResponse, error) {
		value, err := s.store.GetPolicy(ctx, groupID, id)
		return policyResponse(value), err
	})
}

func (s *service) ListPolicies(ctx context.Context, groupID int64, request core.PageRequest) (core.Page[PolicyResponse], error) {
	page, limit, offset := request.Values()
	key := s.cache.Key(ctx, cachecore.NamespacePolicies, "list", groupID, page, limit)
	return cachecore.Fetch(ctx, s.cache, key, func() (core.Page[PolicyResponse], error) {
		values, total, err := s.store.ListPolicies(ctx, groupID, limit, offset)
		return core.MapPage(values, page, limit, total, policyResponse), err
	})
}

func (s *service) UpdatePolicy(ctx context.Context, groupID, id int64, request UpdatePolicyRequest) (PolicyResponse, error) {
	current, err := s.store.GetPolicy(ctx, groupID, id)
	if err != nil {
		return PolicyResponse{}, err
	}
	if err := s.checkChange(ctx, current.identity(), &request.PolicyChange); err != nil {
		return PolicyResponse{}, err
	}
	value, err := s.store.UpdatePolicy(ctx, groupID, id, request)
	if err == nil {
		s.cache.Invalidate(ctx, cachecore.NamespacePolicies, cachecore.NamespacePolicyConfig)
	}
	return policyResponse(value), err
}

func (s *service) DeletePolicy(ctx context.Context, groupID, id int64, request core.ActorRequest) error {
	err := s.store.DeletePolicy(ctx, groupID, id, request.UpdatedBy)
	if err == nil {
		s.cache.Invalidate(ctx, cachecore.NamespacePolicies, cachecore.NamespacePolicyConfig)
	}
	return err
}

// prepareNew fills the defaults of a new system or custom policy and
// validates it: effective range, details, and the rules of its type's kind.
func (s *service) prepareNew(ctx context.Context, fields *PolicyFields) error {
	if err := validateEffective(fields.EffectiveFrom, fields.EffectiveTo); err != nil {
		return err
	}
	fields.TransactionType, fields.Channel = defaults(fields.TransactionType, fields.Channel)
	fields.Direction = defaultDirection(fields.Direction)
	if fields.WindowType == "" {
		fields.WindowType = WindowTransaction
	}
	if fields.IsEnforced == nil {
		enforced := true
		fields.IsEnforced = &enforced
	}
	return s.check(ctx, identity{typeID: fields.PolicyTypeID, measureID: fields.MeasureParameterID, window: fields.WindowType}, &fields.PolicyChange)
}

// identity is what an existing policy keeps when it changes, plus what
// the change keeps unless it sets it (enforcement, range parameter). id is
// 0 for a new policy.
type identity struct {
	id         int64
	typeID     int64
	measureID  *int64
	window     WindowType
	isEnforced bool
	rangeID    int64
}

func (v Policy) identity() identity {
	return identity{id: v.ID, typeID: v.PolicyTypeID, measureID: v.MeasureParameterID, window: v.WindowType, isEnforced: v.IsEnforced, rangeID: v.RangeParameterID}
}

func (v CustomPolicy) identity() identity {
	return identity{id: v.ID, typeID: v.PolicyTypeID, measureID: v.MeasureParameterID, window: v.WindowType, isEnforced: v.IsEnforced, rangeID: v.RangeParameterID}
}

// checkChange validates a change to an existing policy, whose identity
// stays as it is.
func (s *service) checkChange(ctx context.Context, current identity, change *PolicyChange) error {
	if change.EffectiveFrom == nil {
		return core.ErrBadRequest.WithMessage("effectiveFrom is required")
	}
	if !validWindow(*change.EffectiveFrom, change.EffectiveTo) {
		return core.ErrBadRequest.WithMessage("effectiveFrom must be before effectiveTo")
	}
	if change.IsEnforced == nil {
		change.IsEnforced = &current.isEnforced
	}
	return s.check(ctx, current, change)
}

// check validates a policy as it will be: its details' ranges, each detail
// against the rules of its type's kind with the parameters it refers to,
// and its dependencies against the catalog (no cycle). It sorts the
// details by range and defaults the range parameter (the current one, or
// AMOUNT). A policy's identity is immutable, so reading the catalog before
// the write cannot race with it.
func (s *service) check(ctx context.Context, current identity, change *PolicyChange) error {
	if err := sortDetails(change.Details); err != nil {
		return err
	}
	policyType, err := s.store.GetType(ctx, current.typeID)
	if errors.Is(err, core.ErrNotFound) {
		return core.ErrBadRequest.WithMessage(fmt.Sprintf("policy type %d not found", current.typeID))
	}
	if err != nil {
		return err
	}
	catalog, err := s.parameters.Catalog(ctx)
	if err != nil {
		return err
	}
	if change.RangeParameterID == nil {
		change.RangeParameterID = &current.rangeID
		if current.rangeID == 0 {
			amount, _ := catalog.ByCode(parameter.Amount)
			change.RangeParameterID = &amount.ID
		}
	}
	refs := refs{catalog: catalog}
	spec := Spec{Kind: policyType.Kind, Parameter: refs.of("parameter", policyType.ParameterID), Measure: refs.of("measureParameterId", current.measureID), Window: current.window, Range: refs.of("rangeParameterId", change.RangeParameterID)}
	candidate := Policy{ID: current.id, ParameterID: policyType.ParameterID, MeasureParameterID: current.measureID, RangeParameterID: *change.RangeParameterID}
	for i, detail := range change.Details {
		detailSpec := detail.spec(spec)
		detailSpec.Base = refs.of(fmt.Sprintf("details[%d].baseParameterId", i), detail.BaseParameterID)
		if refs.err != nil {
			return refs.err
		}
		if err := s.rules.Check(detailSpec); err != nil {
			return core.ErrBadRequest.WithMessage(fmt.Sprintf("details[%d]: %s", i, err))
		}
		candidate.Details = append(candidate.Details, Detail{BaseParameterID: detail.BaseParameterID})
	}
	return s.parameters.CheckPolicy(ctx, current.id, candidate.Dependencies())
}

// refs resolves the parameters a policy refers to; the first one not in
// the catalog (unknown or inactive) is err.
type refs struct {
	catalog parameter.Catalog
	err     error
}

func (r *refs) of(field string, id *int64) Ref {
	if id == nil || r.err != nil {
		return Ref{}
	}
	value, ok := r.catalog.Get(*id)
	if !ok {
		r.err = core.ErrBadRequest.WithMessage(fmt.Sprintf("%s: parameter %d is not an active parameter", field, *id))
		return Ref{}
	}
	return Ref{Code: value.Code, Source: value.Source}
}

// sortDetails orders details by range and checks the ranges: each starts
// at 0 or more, ends after it starts, and none overlaps the next.
func sortDetails(details []DetailRequest) error {
	if len(details) == 0 {
		return core.ErrBadRequest.WithMessage("details needs at least one detail")
	}
	slices.SortFunc(details, func(a, b DetailRequest) int { return a.RangeFrom.Cmp(b.RangeFrom) })
	for i, detail := range details {
		if detail.Value == nil {
			return core.ErrBadRequest.WithMessage(fmt.Sprintf("details[%d]: value is required", i))
		}
		if detail.RangeFrom.IsNegative() {
			return core.ErrBadRequest.WithMessage(fmt.Sprintf("details[%d]: rangeFrom cannot be negative", i))
		}
		if detail.RangeTo != nil && !detail.RangeTo.GreaterThan(detail.RangeFrom) {
			return core.ErrBadRequest.WithMessage(fmt.Sprintf("details[%d]: rangeTo must be after rangeFrom", i))
		}
		if next := i + 1; next < len(details) && (detail.RangeTo == nil || detail.RangeTo.GreaterThan(details[next].RangeFrom)) {
			return core.ErrBadRequest.WithMessage(fmt.Sprintf("details[%d] and details[%d]: ranges overlap", i, next))
		}
	}
	return nil
}

func validWindow(from time.Time, to *time.Time) bool {
	return to == nil || from.Before(*to)
}

// validateEffective checks an optional effective range on create; an omitted
// effectiveFrom defaults to now.
func validateEffective(from, to *time.Time) error {
	if from != nil && !validWindow(*from, to) {
		return core.ErrBadRequest.WithMessage("effectiveFrom must be before effectiveTo")
	}
	if from == nil && to != nil && !time.Now().Before(*to) {
		return core.ErrBadRequest.WithMessage("effectiveTo must be in the future when effectiveFrom is omitted")
	}
	return nil
}

func (s *service) CreateCustomPolicy(ctx context.Context, walletID string, request CreateCustomPolicyRequest) (CustomPolicyResponse, error) {
	if err := s.prepareNew(ctx, &request.PolicyFields); err != nil {
		return CustomPolicyResponse{}, err
	}
	value, err := s.store.CreateCustomPolicy(ctx, walletID, request)
	if err == nil {
		s.cache.Invalidate(ctx, cachecore.NamespaceCustomPolicies, cachecore.NamespacePolicyConfig)
	}
	return customPolicyResponse(value), err
}

func (s *service) GetCustomPolicy(ctx context.Context, walletID string, id int64) (CustomPolicyResponse, error) {
	key := s.cache.Key(ctx, cachecore.NamespaceCustomPolicies, "item", walletID, id)
	return cachecore.Fetch(ctx, s.cache, key, func() (CustomPolicyResponse, error) {
		value, err := s.store.GetCustomPolicy(ctx, walletID, id)
		return customPolicyResponse(value), err
	})
}

func (s *service) ListCustomPolicies(ctx context.Context, walletID string, request core.PageRequest) (core.Page[CustomPolicyResponse], error) {
	page, limit, offset := request.Values()
	key := s.cache.Key(ctx, cachecore.NamespaceCustomPolicies, "list", walletID, page, limit)
	return cachecore.Fetch(ctx, s.cache, key, func() (core.Page[CustomPolicyResponse], error) {
		values, total, err := s.store.ListCustomPolicies(ctx, walletID, limit, offset)
		return core.MapPage(values, page, limit, total, customPolicyResponse), err
	})
}

func (s *service) UpdateCustomPolicy(ctx context.Context, walletID string, id int64, request UpdateCustomPolicyRequest) (CustomPolicyResponse, error) {
	current, err := s.store.GetCustomPolicy(ctx, walletID, id)
	if err != nil {
		return CustomPolicyResponse{}, err
	}
	if err := s.checkChange(ctx, current.identity(), &request.PolicyChange); err != nil {
		return CustomPolicyResponse{}, err
	}
	value, err := s.store.UpdateCustomPolicy(ctx, walletID, id, request)
	if err == nil {
		s.cache.Invalidate(ctx, cachecore.NamespaceCustomPolicies, cachecore.NamespacePolicyConfig)
	}
	return customPolicyResponse(value), err
}

func (s *service) DeleteCustomPolicy(ctx context.Context, walletID string, id int64, request core.ActorRequest) error {
	err := s.store.DeleteCustomPolicy(ctx, walletID, id, request.UpdatedBy)
	if err == nil {
		s.cache.Invalidate(ctx, cachecore.NamespaceCustomPolicies, cachecore.NamespacePolicyConfig)
	}
	return err
}

// spec is how the detail reads its value, in a policy whose own fields
// (kind, parameter, measure, window, range) are in policy; check adds the
// base.
func (d DetailRequest) spec(policy Spec) Spec {
	policy.ValueType, policy.Operator, policy.Value, policy.Cap = d.ValueType, d.Operator, *d.Value, d.Cap
	return policy
}
