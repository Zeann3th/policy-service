package reservation

import (
	"errors"
	"fmt"
	"time"

	"github.com/shopspring/decimal"
	"github.com/zeann3th/policy-service/internal/core/parameter"
	"github.com/zeann3th/policy-service/internal/core/policy"
)

var hundred = decimal.NewFromInt(100)

const moneyPlaces = 4

// tracked reports whether a policy accumulates usage: it is enforced, its
// window adds up and it measures a parameter the engine computes.
func tracked(p policy.Policy, catalog parameter.Catalog) bool {
	if !p.IsEnforced || !accumulates(p.WindowType) || p.MeasureParameterID == nil {
		return false
	}
	measure, ok := catalog.Get(*p.MeasureParameterID)
	return ok && measure.Source.Computed()
}

func usageKey(walletID string, p policy.Policy, at time.Time) UsageKey {
	var measureID int64
	if p.MeasureParameterID != nil {
		measureID = *p.MeasureParameterID
	}
	return UsageKey{
		WalletID:        walletID,
		PolicyTypeID:    p.PolicyTypeID,
		TransactionType: p.TransactionType,
		Channel:         p.Channel,
		Direction:       p.Direction,
		WindowType:      p.WindowType,
		ParameterID:     measureID,
		WindowStart:     windowStart(p.WindowType, at),
	}
}

// rule is a policy with the detail the transaction takes: the one whose
// range holds the policy's range parameter.
type rule struct {
	policy.Policy
	detail policy.Detail
}

// evaluation is one side's state while the engine computes its parameters
// and applies its policies.
type evaluation struct {
	walletID string
	at       time.Time
	catalog  parameter.Catalog
	usage    map[UsageKey]decimal.Decimal
	// values are the parameters computed so far, by id.
	values map[int64]decimal.Decimal
	// acted holds the parameters a policy acted on, directly or through
	// what they read: the ones reported as charges.
	acted   map[int64]bool
	result  PartyResult
	entries []LedgerEntry
}

func (e *evaluation) appliedPolicy(r rule) AppliedPolicy {
	return AppliedPolicy{
		PolicyID:        r.ID,
		DetailID:        r.detail.ID,
		PolicyType:      r.PolicyType,
		Kind:            r.Kind,
		Parameter:       e.catalog.Code(r.ParameterID),
		Measure:         e.catalog.Code(r.MeasureParameterID),
		Source:          r.Source,
		TransactionType: r.TransactionType,
		Channel:         r.Channel,
		Direction:       r.Direction,
		WindowType:      r.WindowType,
		RangeParameter:  e.catalog.Code(&r.RangeParameterID),
		RangeFrom:       r.detail.RangeFrom,
		RangeTo:         r.detail.RangeTo,
		ValueType:       r.detail.ValueType,
		Base:            e.catalog.Code(r.detail.BaseParameterID),
		Operator:        r.detail.Operator,
		Value:           r.detail.Value,
		Cap:             r.detail.Cap,
	}
}

// apply records a policy's result once it is final.
func (e *evaluation) apply(applied AppliedPolicy) {
	e.result.AppliedPolicies = append(e.result.AppliedPolicies, applied)
}

// value is a parameter computed by now; the order of evaluation computes
// every parameter before what reads it, so a missing one is a bug.
func (e *evaluation) value(p policy.Policy, id int64) (decimal.Decimal, error) {
	value, ok := e.values[id]
	if !ok {
		return decimal.Zero, errorf(p, "parameter %d has no value yet", id)
	}
	return value, nil
}

// measured is what the transaction adds to a policy's measure: the
// measure's value (COUNT is 1).
func (e *evaluation) measured(r rule) (decimal.Decimal, error) {
	return e.value(r.Policy, *r.MeasureParameterID)
}

// rules picks each policy's detail by its range parameter. A policy with
// no detail for the transaction does not apply.
func (e *evaluation) rules(policies []policy.Policy) ([]rule, error) {
	result := make([]rule, 0, len(policies))
	for _, p := range policies {
		x, err := e.value(p, p.RangeParameterID)
		if err != nil {
			return nil, err
		}
		if detail, ok := p.Detail(x); ok {
			result = append(result, rule{Policy: p, detail: detail})
		}
	}
	return result, nil
}

// used is a policy's usage before this transaction: its window total, or
// zero when it keeps none (a TRANSACTION window looks at the transaction
// alone).
func (e *evaluation) used(r rule) decimal.Decimal {
	if !tracked(r.Policy, e.catalog) {
		return decimal.Zero
	}
	return e.usage[usageKey(e.walletID, r.Policy, e.at)]
}

// track adds delta to a tracked policy's window and records the RESERVE
// entry; bound is the detail's limit (its value, or its cap for a charge).
// It returns the usage before this transaction. A policy that keeps no
// usage records nothing, so every kind can call it alike.
func (e *evaluation) track(r rule, delta, bound decimal.Decimal, applied *AppliedPolicy) decimal.Decimal {
	if !tracked(r.Policy, e.catalog) {
		return decimal.Zero
	}
	key := usageKey(e.walletID, r.Policy, e.at)
	current := e.usage[key]
	total := current.Add(delta)
	applied.WindowStart = key.WindowStart.Format(time.DateOnly)
	applied.Usage = &total
	var operator *policy.Operator
	if r.detail.Operator != "" {
		operator = &r.detail.Operator
	}
	if !delta.IsZero() {
		e.entries = append(e.entries, LedgerEntry{
			EntryType:      EntryReserve,
			UsageKey:       key,
			Delta:          delta,
			PolicyID:       &r.ID,
			PolicyTypeCode: r.PolicyType,
			Operator:       operator,
			LimitValue:     &bound,
		})
	}
	return current
}

// inputs are the values the engine fills from a transaction, by code.
func inputs(amount decimal.Decimal) map[string]decimal.Decimal {
	return map[string]decimal.Decimal{parameter.Amount: amount, parameter.Count: decimal.NewFromInt(1)}
}

// evaluate applies one side's policies to a transaction of amount at time
// at. It computes the catalog's parameters in dependency order: each
// POLICY parameter is waived by its waivers and charged by its charges,
// each EXPR from what it reads; then the limits check their measures.
// usage holds the current window totals of the side's tracked policies.
// It returns the side's result and the RESERVE entries to record if the
// reservation goes through.
func evaluate(walletID string, amount decimal.Decimal, policies []policy.Policy, catalog parameter.Catalog, usage map[UsageKey]decimal.Decimal, at time.Time) (PartyResult, []LedgerEntry, error) {
	e := &evaluation{
		walletID: walletID,
		at:       at,
		catalog:  catalog,
		usage:    usage,
		values:   map[int64]decimal.Decimal{},
		acted:    map[int64]bool{},
		result:   PartyResult{WalletID: walletID, Charges: []Charge{}, AppliedPolicies: make([]AppliedPolicy, 0, len(policies))},
	}
	byKind := byKind(policies, catalog)
	var dependencies []parameter.Dependency
	for _, byParameter := range byKind {
		for _, values := range byParameter {
			for _, p := range values {
				dependencies = append(dependencies, p.Dependencies()...)
			}
		}
	}
	order, err := catalog.Order(dependencies)
	if err != nil {
		return PartyResult{}, nil, err
	}
	given := inputs(amount)
	for _, value := range order {
		if err := e.compute(value, given, byKind); err != nil {
			return PartyResult{}, nil, err
		}
	}
	limits, err := e.rules(byKind[policy.KindLimit][0])
	if err != nil {
		return PartyResult{}, nil, err
	}
	if err := limitKind.process(e, limits); err != nil {
		return PartyResult{}, nil, err
	}
	for _, value := range order {
		if value.Reported && e.acted[value.ID] {
			e.result.Charges = append(e.result.Charges, Charge{Parameter: value.Code, Amount: e.values[value.ID].Round(moneyPlaces)})
		}
	}
	return e.result, e.entries, nil
}

// byKind groups the policies the engine evaluates by kind and, for the
// kinds acting on a parameter, by that parameter (LIMIT under 0). A policy
// that is not enforced is config only (returned by GET /v1/policies, e.g.
// a BALANCE limit for the accounting service); one of an unknown kind, or
// acting on a parameter outside the catalog, does nothing.
func byKind(policies []policy.Policy, catalog parameter.Catalog) map[policy.Kind]map[int64][]policy.Policy {
	result := map[policy.Kind]map[int64][]policy.Policy{}
	for _, p := range policies {
		if _, ok := kinds.byKind[p.Kind]; !ok || !p.IsEnforced {
			continue
		}
		var target int64
		if p.ParameterID != nil {
			if _, ok := catalog.Get(*p.ParameterID); !ok {
				continue
			}
			target = *p.ParameterID
		}
		if result[p.Kind] == nil {
			result[p.Kind] = map[int64][]policy.Policy{}
		}
		result[p.Kind][target] = append(result[p.Kind][target], p)
	}
	return result
}

// compute sets one parameter's value, by its source.
func (e *evaluation) compute(value parameter.Parameter, given map[string]decimal.Decimal, byKind map[policy.Kind]map[int64][]policy.Policy) error {
	switch value.Source {
	case parameter.SourceInput:
		if input, ok := given[value.Code]; ok {
			e.values[value.ID] = input
		}
	case parameter.SourcePolicy:
		waivers, err := e.rules(byKind[policy.KindWaiver][value.ID])
		if err != nil {
			return err
		}
		charges, err := e.rules(byKind[policy.KindCharge][value.ID])
		if err != nil {
			return err
		}
		waived := waiverKind.process(e, waivers)
		total, err := chargeKind.process(e, charges, waived)
		if err != nil {
			return err
		}
		e.values[value.ID], e.acted[value.ID] = total, len(charges) > 0
	case parameter.SourceExpr:
		expression, _ := e.catalog.Expression(value.ID)
		result, err := expression.Eval(func(code string) (decimal.Decimal, bool) {
			input, ok := e.catalog.ByCode(code)
			if !ok {
				return decimal.Zero, false
			}
			v, ok := e.values[input.ID]
			e.acted[value.ID] = e.acted[value.ID] || e.acted[input.ID]
			return v, ok
		})
		if errors.Is(err, parameter.ErrNoValue) {
			return nil // reads a parameter no transaction has (EXTERNAL): none either
		}
		if err != nil {
			return fmt.Errorf("parameter %s: %w", value.Code, err)
		}
		e.values[value.ID] = result
	}
	return nil
}

// errorf prefixes an evaluation error with the policy it is about.
func errorf(p policy.Policy, format string, args ...any) error {
	return fmt.Errorf("policy %d (%s): %s", p.ID, p.PolicyType, fmt.Sprintf(format, args...))
}
