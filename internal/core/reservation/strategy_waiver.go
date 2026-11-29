package reservation

import (
	"github.com/zeann3th/policy-service/internal/core/policy"
)

// waiverBehaviour waives its parameter (every charge adding to it is 0)
// while every waiver of it covering the transaction still has room: its
// usage before the transaction, in its measure, is below its value ("the
// first 5 transfers a day are free, 3 of them TI0001"), so the strictest
// one wins. Over a TRANSACTION window there is no prior usage, so any
// positive value has room. Each waiver says whether it had room (Waived);
// a waiver never violates. Every covered transaction counts, waived or not.
type waiverBehaviour struct{}

var waiverRules = []specRule{
	requires(policy.KindWaiver, fieldParameter, ": what is waived"),
	acting(policy.KindWaiver),
	requires(policy.KindWaiver, fieldMeasure, ": what is counted"),
	computed(policy.KindWaiver, fieldMeasure),
	forbids(policy.KindWaiver, fieldOperator, ": free while usage < value"),
	forbids(policy.KindWaiver, fieldValueType, ": the value is the bound"),
	forbids(policy.KindWaiver, fieldBase, ""),
	forbids(policy.KindWaiver, fieldCap, ": the value is the bound"),
}

func (waiverBehaviour) kind() policy.Kind { return policy.KindWaiver }

func (waiverBehaviour) checkType(parameter policy.Ref) error {
	return checkRules(policy.Spec{Parameter: parameter}, waiverRules[:2]...)
}

func (waiverBehaviour) check(spec policy.Spec) error { return checkRules(spec, waiverRules...) }

// process reports whether the parameter is waived.
func (waiverBehaviour) process(e *evaluation, rules []rule) bool {
	covered, room := false, true
	for _, r := range rules {
		delta, err := e.measured(r)
		if err != nil {
			continue // a measure with no value (inactive) does nothing
		}
		applied := e.appliedPolicy(r)
		waived := e.track(r, delta, r.detail.Value, &applied).LessThan(r.detail.Value)
		applied.Waived = &waived
		covered, room = true, room && waived
		e.apply(applied)
	}
	return covered && room
}
