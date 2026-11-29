package reservation

import (
	"errors"
	"fmt"

	"github.com/zeann3th/policy-service/internal/core/parameter"
	"github.com/zeann3th/policy-service/internal/core/policy"
)

// specRule is one thing a policy must satisfy to be written. Each kind
// declares its rules as a list (see the behaviours' rules), checked in
// order; the first broken one is the error.
type specRule struct {
	broken  func(policy.Spec) bool
	message string
}

func checkRules(spec policy.Spec, rules ...specRule) error {
	for _, rule := range rules {
		if rule.broken(spec) {
			return errors.New(rule.message)
		}
	}
	return nil
}

// field is a value field a kind takes or not.
type field struct {
	article, name string
	set           func(policy.Spec) bool
	ref           func(policy.Spec) policy.Ref // the parameter it refers to, if it is one
}

func refField(article, name string, ref func(policy.Spec) policy.Ref) field {
	return field{article: article, name: name, set: func(s policy.Spec) bool { return ref(s).Set() }, ref: ref}
}

var (
	fieldParameter = refField("a", "parameter", func(s policy.Spec) policy.Ref { return s.Parameter })
	fieldMeasure   = refField("a", "measure", func(s policy.Spec) policy.Ref { return s.Measure })
	fieldBase      = refField("a", "base", func(s policy.Spec) policy.Ref { return s.Base })
	fieldOperator  = field{article: "an", name: "operator", set: func(s policy.Spec) bool { return s.Operator != "" }}
	fieldValueType = field{article: "a", name: "valueType", set: func(s policy.Spec) bool { return s.ValueType != "" }}
	fieldCap       = field{article: "a", name: "cap", set: func(s policy.Spec) bool { return s.Cap != nil }}
)

// requires breaks when the field is missing; why says what it is for.
func requires(kind policy.Kind, f field, why string) specRule {
	return specRule{
		broken:  func(s policy.Spec) bool { return !f.set(s) },
		message: fmt.Sprintf("%s policies need %s %s%s", kind, f.article, f.name, why),
	}
}

// forbids breaks when the field is set; why says what to use instead.
func forbids(kind policy.Kind, f field, why string) specRule {
	return specRule{
		broken:  f.set,
		message: fmt.Sprintf("%s policies take no %s%s", kind, f.name, why),
	}
}

// computed breaks when a parameter field refers to one the engine never
// computes (EXTERNAL).
func computed(kind policy.Kind, f field) specRule {
	return specRule{
		broken:  func(s policy.Spec) bool { ref := f.ref(s); return ref.Set() && !ref.Source.Computed() },
		message: fmt.Sprintf("%s policies need %s %s the engine computes, not %s", kind, f.article, f.name, parameter.SourceExternal),
	}
}

// acting breaks when a type acts on a parameter policies do not add to.
func acting(kind policy.Kind) specRule {
	return specRule{
		broken:  func(s policy.Spec) bool { return s.Parameter.Set() && s.Parameter.Source != parameter.SourcePolicy },
		message: fmt.Sprintf("%s types act on a %s parameter", kind, parameter.SourcePolicy),
	}
}

// valueType narrows a rule to details of that value type.
func valueType(value policy.ValueType, rule specRule) specRule {
	return specRule{
		broken:  func(s policy.Spec) bool { return s.ValueType == value && rule.broken(s) },
		message: rule.message,
	}
}

// accumulating narrows a rule to policies whose window adds up usage.
func accumulating(rule specRule) specRule {
	return specRule{
		broken:  func(s policy.Spec) bool { return accumulates(s.Window) && rule.broken(s) },
		message: rule.message,
	}
}

// perTransaction narrows a rule to policies over a TRANSACTION window.
func perTransaction(rule specRule) specRule {
	return specRule{
		broken:  func(s policy.Spec) bool { return !accumulates(s.Window) && rule.broken(s) },
		message: rule.message,
	}
}
