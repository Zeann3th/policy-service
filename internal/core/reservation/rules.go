package reservation

import (
	"fmt"

	"github.com/zeann3th/policy-service/internal/core/policy"
)

// rules checks policies with the same behaviours that evaluate them, so
// what can be written is exactly what can be evaluated. Cycles between
// parameters are checked by the parameter catalog.
type rules struct{}

// NewRules returns the policy.Rules of the registered kinds.
func NewRules() policy.Rules { return rules{} }

// commonRules hold for every kind; each behaviour adds its own.
var commonRules = []specRule{
	{broken: func(s policy.Spec) bool { return s.Value.IsNegative() }, message: "value cannot be negative: parameters say how it combines"},
	{broken: func(s policy.Spec) bool { return s.Cap != nil && s.Cap.IsNegative() }, message: "cap cannot be negative"},
	{broken: func(s policy.Spec) bool { return !s.Window.Valid() }, message: fmt.Sprintf("window must be one of %v", policy.Windows())},
	{broken: func(s policy.Spec) bool { return s.Operator != "" && !s.Operator.Valid() }, message: fmt.Sprintf("operator must be one of %v", policy.Operators())},
	{broken: func(s policy.Spec) bool { return s.ValueType != "" && !s.ValueType.Valid() }, message: fmt.Sprintf("valueType must be one of %v", policy.ValueTypes())},
	{broken: func(s policy.Spec) bool { return !s.Range.Set() || !s.Range.Source.Computed() }, message: "rangeParameterId must be a parameter the engine computes"},
	{broken: func(s policy.Spec) bool { return s.Base.Set() && !s.Base.Source.Computed() }, message: "baseParameterId must be a parameter the engine computes"},
}

func (rules) behaviour(kind policy.Kind) (behaviour, error) {
	value, ok := kinds.byKind[kind]
	if !ok {
		return nil, fmt.Errorf("kind must be one of %v", policy.Kinds())
	}
	return value, nil
}

func (r rules) CheckType(kind policy.Kind, parameter policy.Ref) error {
	value, err := r.behaviour(kind)
	if err != nil {
		return err
	}
	return value.checkType(parameter)
}

func (r rules) Check(spec policy.Spec) error {
	value, err := r.behaviour(spec.Kind)
	if err != nil {
		return err
	}
	if err := checkRules(spec, commonRules...); err != nil {
		return err
	}
	return value.check(spec)
}
