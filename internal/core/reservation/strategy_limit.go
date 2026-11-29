package reservation

import (
	"github.com/zeann3th/policy-service/internal/core/policy"
)

// limitBehaviour marks a policy violated when its operator fails on what
// the transaction adds to its measure (the measure's value; 1 for COUNT),
// added to the window's usage when the window accumulates. Limits run once
// every parameter is computed, so they may measure any of them (NET_AMOUNT).
type limitBehaviour struct{}

var limitRules = []specRule{
	forbids(policy.KindLimit, fieldParameter, ": it bounds its measure"),
	requires(policy.KindLimit, fieldMeasure, ": what is bounded"),
	requires(policy.KindLimit, fieldOperator, ": how usage compares to the value"),
	forbids(policy.KindLimit, fieldValueType, ": the value is the bound"),
	forbids(policy.KindLimit, fieldBase, ""),
	forbids(policy.KindLimit, fieldCap, ": the value is the bound"),
}

func (limitBehaviour) kind() policy.Kind { return policy.KindLimit }

func (limitBehaviour) checkType(parameter policy.Ref) error {
	return checkRules(policy.Spec{Parameter: parameter}, limitRules[0])
}

func (limitBehaviour) check(spec policy.Spec) error { return checkRules(spec, limitRules...) }

func (limitBehaviour) process(e *evaluation, rules []rule) error {
	for _, r := range rules {
		delta, ok := e.values[*r.MeasureParameterID]
		if !ok {
			continue // measures what this service does not compute (BALANCE)
		}
		applied := e.appliedPolicy(r)
		total := e.track(r, delta, r.detail.Value, &applied).Add(delta)
		applied.Violated = !r.detail.Operator.Satisfied(total, r.detail.Value)
		e.apply(applied)
	}
	return nil
}
