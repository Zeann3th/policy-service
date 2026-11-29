package reservation

import (
	"github.com/shopspring/decimal"
	"github.com/zeann3th/policy-service/internal/core/policy"
)

// chargeBehaviour adds a line per policy to its parameter: the detail's
// value (FLAT) or a percentage of its base (PERCENTAGE), 0 while the
// parameter is waived, at most its cap (per transaction, or per window in
// its measure). The parameter is the sum of its lines; how it combines
// with others (a discount at most the fee) is up to the EXPR parameters.
type chargeBehaviour struct{}

var chargeRules = []specRule{
	requires(policy.KindCharge, fieldParameter, ": what is charged"),
	acting(policy.KindCharge),
	forbids(policy.KindCharge, fieldOperator, ""),
	requires(policy.KindCharge, fieldValueType, ": FLAT or PERCENTAGE"),
	valueType(policy.ValueFlat, forbids(policy.KindCharge, fieldBase, " with valueType FLAT: the value is the amount")),
	valueType(policy.ValuePercentage, requires(policy.KindCharge, fieldBase, " with valueType PERCENTAGE: what the value is a percentage of")),
	perTransaction(forbids(policy.KindCharge, fieldMeasure, " per transaction: the cap is money")),
	accumulating(requires(policy.KindCharge, fieldCap, " with a DAILY, MONTHLY or LIFETIME window: what is charged per window")),
	accumulating(requires(policy.KindCharge, fieldMeasure, " with a DAILY, MONTHLY or LIFETIME window: what the cap counts")),
	computed(policy.KindCharge, fieldMeasure),
}

func (chargeBehaviour) kind() policy.Kind { return policy.KindCharge }

func (chargeBehaviour) checkType(parameter policy.Ref) error {
	return checkRules(policy.Spec{Parameter: parameter}, chargeRules[:2]...)
}

func (chargeBehaviour) check(spec policy.Spec) error { return checkRules(spec, chargeRules...) }

// process returns the parameter's value: the sum of its lines.
func (chargeBehaviour) process(e *evaluation, rules []rule, waived bool) (decimal.Decimal, error) {
	total := decimal.Zero
	for _, r := range rules {
		amount, err := price(e, r)
		if err != nil {
			return decimal.Zero, err
		}
		if waived {
			amount = decimal.Zero
		}
		applied := e.appliedPolicy(r)
		amount, err = capped(e, r, amount, &applied)
		if err != nil {
			return decimal.Zero, err
		}
		rounded := amount.Round(moneyPlaces)
		applied.Charge = &rounded
		e.apply(applied)
		total = total.Add(amount)
	}
	return total, nil
}

// price is a detail's flat value, or a percentage of its base.
func price(e *evaluation, r rule) (decimal.Decimal, error) {
	if r.detail.ValueType != policy.ValuePercentage {
		return r.detail.Value, nil
	}
	base, err := e.value(r.Policy, *r.detail.BaseParameterID)
	if err != nil {
		return decimal.Zero, err
	}
	return base.Mul(r.detail.Value).Div(hundred), nil
}

// capped limits a line by its detail's cap and records what it used of
// it. Over a TRANSACTION window the line is at most the cap. Over an
// accumulating one the window's usage is at most the cap: measured in the
// policy's own parameter, a line counts what it charges and is cut to the
// room left; measured in anything else (COUNT), it counts the measure and
// is charged in full while it fits, nothing after. Without a cap the line
// is charged in full.
func capped(e *evaluation, r rule, amount decimal.Decimal, applied *AppliedPolicy) (decimal.Decimal, error) {
	limit := r.detail.Cap
	if limit == nil || amount.IsZero() {
		return amount, nil
	}
	room := limit.Sub(e.used(r))
	if !tracked(r.Policy, e.catalog) || *r.MeasureParameterID == *r.ParameterID {
		amount = decimal.Max(decimal.Min(amount, room), decimal.Zero)
		e.track(r, amount, *limit, applied)
		return amount, nil
	}
	delta, err := e.measured(r)
	if err != nil {
		return decimal.Zero, err
	}
	if room.LessThan(delta) {
		amount, delta = decimal.Zero, decimal.Zero
	}
	e.track(r, delta, *limit, applied)
	return amount, nil
}
