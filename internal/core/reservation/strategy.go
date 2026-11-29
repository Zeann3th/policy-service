package reservation

import (
	"fmt"

	"github.com/zeann3th/policy-service/internal/core/policy"
)

// behaviour is what a kind takes: the parameter its types act on
// (checkType) and the fields of its policies' details (check), both used
// when they are written. How it evaluates is its process method, called by
// evaluate in the order the parameters give.
type behaviour interface {
	kind() policy.Kind
	checkType(parameter policy.Ref) error
	check(policy.Spec) error
}

// registry holds one behaviour per kind.
type registry struct {
	order  []behaviour
	byKind map[policy.Kind]behaviour
}

func newRegistry(values ...behaviour) registry {
	r := registry{byKind: make(map[policy.Kind]behaviour, len(values))}
	for _, value := range values {
		if _, ok := r.byKind[value.kind()]; ok {
			panic(fmt.Sprintf("kind %s registered twice", value.kind()))
		}
		r.byKind[value.kind()] = value
		r.order = append(r.order, value)
	}
	return r
}

var (
	limitKind  = limitBehaviour{}
	waiverKind = waiverBehaviour{}
	chargeKind = chargeBehaviour{}
)

// kinds are the behaviours the engine knows. They are generic: what a
// policy acts on is its type's parameter, and the order of evaluation
// comes from the parameters' dependencies, so a new fee, discount or tax
// is data. To add a kind: declare it in package policy, write its
// behaviour, register it here and call its process from evaluate.
var kinds = newRegistry(limitKind, waiverKind, chargeKind)
