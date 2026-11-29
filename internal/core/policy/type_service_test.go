package policy

import (
	"context"
	"testing"

	"github.com/shopspring/decimal"
	"github.com/zeann3th/policy-service/internal/core/parameter"
)

// typeStore serves one policy type; the rest of PolicyStore is not used by
// check.
type typeStore struct {
	PolicyStore
	policyType PolicyType
}

func (s typeStore) GetType(context.Context, int64) (PolicyType, error) { return s.policyType, nil }

type recordedRules struct{ specs *[]Spec }

func (r recordedRules) CheckType(Kind, Ref) error { return nil }

func (r recordedRules) Check(spec Spec) error { *r.specs = append(*r.specs, spec); return nil }

// parameters serves a small catalog and records the dependencies checked.
type parameters struct {
	parameter.Service
	checked *[]parameter.Dependency
}

func (parameters) Catalog(context.Context) (parameter.Catalog, error) {
	return parameter.NewCatalog([]parameter.Parameter{
		{ID: 1, Code: parameter.Amount, Source: parameter.SourceInput},
		{ID: 4, Code: "FEE", Source: parameter.SourcePolicy},
		{ID: 5, Code: "FEE_DISCOUNT", Source: parameter.SourcePolicy},
	})
}

func (p parameters) CheckPolicy(_ context.Context, _ int64, dependencies []parameter.Dependency) error {
	*p.checked = dependencies
	return nil
}

func TestCheckResolvesTheTypeAndParametersForEachDetail(t *testing.T) {
	var got []Spec
	var checked []parameter.Dependency
	discount := int64(5)
	s := &service{store: typeStore{policyType: PolicyType{Kind: KindCharge, ParameterID: &discount}}, rules: recordedRules{specs: &got}, parameters: parameters{checked: &checked}}
	ten, end, fee := decimal.NewFromInt(10), decimal.NewFromInt(1000), int64(4)
	change := PolicyChange{RangeParameterID: &fee, Details: []DetailRequest{
		{RangeFrom: end, ValueType: ValueFlat, Value: &ten},
		{RangeTo: &end, ValueType: ValuePercentage, BaseParameterID: &fee, Value: &ten},
	}}
	if err := s.check(context.Background(), identity{typeID: 1, window: WindowTransaction}, &change); err != nil {
		t.Fatal(err)
	}
	// sorted by range: the percentage first
	if len(got) != 2 || got[0].Kind != KindCharge || got[0].Parameter.Code != "FEE_DISCOUNT" || got[0].Range.Code != "FEE" ||
		got[0].ValueType != ValuePercentage || got[0].Base.Code != "FEE" || got[0].Base.Source != parameter.SourcePolicy || got[1].Base.Set() {
		t.Fatalf("specs = %#v, want the type's kind and parameter, the range and bases by code, in range order", got)
	}
	if len(checked) != 2 || checked[0] != (parameter.Dependency{Parameter: 5, Input: 4}) {
		t.Fatalf("dependencies = %v, want FEE_DISCOUNT on FEE (range and base)", checked)
	}
}

func TestCheckDefaultsTheRangeToTheAmount(t *testing.T) {
	var got []Spec
	var checked []parameter.Dependency
	s := &service{store: typeStore{policyType: PolicyType{Kind: KindLimit}}, rules: recordedRules{specs: &got}, parameters: parameters{checked: &checked}}
	ten := decimal.NewFromInt(10)
	change := PolicyChange{Details: []DetailRequest{{Operator: OpLTE, Value: &ten}}}
	if err := s.check(context.Background(), identity{typeID: 1, window: WindowTransaction}, &change); err != nil {
		t.Fatal(err)
	}
	if change.RangeParameterID == nil || *change.RangeParameterID != 1 || got[0].Range.Code != parameter.Amount {
		t.Fatalf("range = %v, want AMOUNT", change.RangeParameterID)
	}
}

func TestCheckRejectsAnInactiveParameter(t *testing.T) {
	var got []Spec
	var checked []parameter.Dependency
	s := &service{store: typeStore{policyType: PolicyType{Kind: KindLimit}}, rules: recordedRules{specs: &got}, parameters: parameters{checked: &checked}}
	ten, gone := decimal.NewFromInt(10), int64(42)
	change := PolicyChange{RangeParameterID: &gone, Details: []DetailRequest{{Operator: OpLTE, Value: &ten}}}
	if err := s.check(context.Background(), identity{typeID: 1, window: WindowTransaction}, &change); err == nil {
		t.Fatal("parameter 42 is not in the catalog: want an error")
	}
}
