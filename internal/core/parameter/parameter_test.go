package parameter

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/zeann3th/policy-service/internal/core"
	cachecore "github.com/zeann3th/policy-service/internal/core/cache"
)

func d(value string) decimal.Decimal { return decimal.RequireFromString(value) }

func ptr[T any](value T) *T { return &value }

func lookup(values map[string]string) Lookup {
	return func(code string) (decimal.Decimal, bool) {
		value, ok := values[code]
		if !ok {
			return decimal.Zero, false
		}
		return d(value), true
	}
}

func TestExpressionsAreExactDecimalArithmetic(t *testing.T) {
	values := lookup(map[string]string{"FEE": "100", "FEE_DISCOUNT": "300", "CASHBACK": "0.1", "AMOUNT": "0.2"})
	for text, want := range map[string]string{
		"FEE - min(FEE_DISCOUNT, FEE)":                   "0",
		"min(FEE_DISCOUNT, FEE) + min(CASHBACK, AMOUNT)": "100.1",
		"CASHBACK + AMOUNT":                              "0.3", // no float rounding
		"FEE * 2 + 1":                                    "201",
		"FEE * (2 + 1)":                                  "300",
		"FEE / 4":                                        "25",
		"-FEE + 150":                                     "50",
		"max(FEE, FEE_DISCOUNT, 1000)":                   "1000",
		"fee - 1":                                        "99", // codes are upper-cased
	} {
		expression, err := Parse(text)
		if err != nil {
			t.Fatalf("%s: %v", text, err)
		}
		got, err := expression.Eval(values)
		if err != nil || !got.Equal(d(want)) {
			t.Errorf("%s = %s, %v; want %s", text, got, err, want)
		}
	}
}

func TestExpressionReportsWhatItReads(t *testing.T) {
	expression, err := Parse("min(FEE_DISCOUNT, FEE) + min(CASHBACK, AMOUNT) - FEE")
	if err != nil {
		t.Fatal(err)
	}
	if got := expression.Names(); !slices.Equal(got, []string{"FEE_DISCOUNT", "FEE", "CASHBACK", "AMOUNT"}) {
		t.Fatalf("names = %v", got)
	}
}

func TestBadExpressionsAreRejected(t *testing.T) {
	for _, text := range []string{"", "FEE +", "(FEE", "FEE)", "sum(FEE, TAX)", "min(FEE)", "FEE % 2", "1.2.3", "FEE TAX"} {
		if _, err := Parse(text); err == nil {
			t.Errorf("%q: want a parse error", text)
		}
	}
	expression, _ := Parse("FEE / TAX")
	if _, err := expression.Eval(lookup(map[string]string{"FEE": "1", "TAX": "0"})); err == nil {
		t.Error("division by zero must be an error")
	}
	if _, err := expression.Eval(lookup(map[string]string{"FEE": "1"})); !errors.Is(err, ErrNoValue) {
		t.Errorf("a missing value = %v, want ErrNoValue", err)
	}
}

var seeded = []Parameter{
	{ID: 1, Code: Amount, Source: SourceInput, Active: true},
	{ID: 2, Code: Count, Source: SourceInput, Active: true},
	{ID: 3, Code: "BALANCE", Source: SourceExternal, Active: true},
	{ID: 4, Code: "FEE", Source: SourcePolicy, Active: true},
	{ID: 5, Code: "FEE_DISCOUNT", Source: SourcePolicy, Active: true},
	{ID: 6, Code: "CASHBACK", Source: SourcePolicy, Active: true},
	{ID: 7, Code: "DISCOUNT", Source: SourceExpr, Expression: ptr("min(FEE_DISCOUNT, FEE) + min(CASHBACK, AMOUNT)"), Active: true},
	{ID: 8, Code: "NET_FEE", Source: SourceExpr, Expression: ptr("FEE - min(FEE_DISCOUNT, FEE)"), Active: true},
	{ID: 9, Code: "TAX", Source: SourcePolicy, Active: true},
}

func codes(values []Parameter) []string {
	result := make([]string, len(values))
	for i, value := range values {
		result[i] = value.Code
	}
	return result
}

func TestCatalogOrdersByDependencies(t *testing.T) {
	catalog, err := NewCatalog(seeded)
	if err != nil {
		t.Fatal(err)
	}
	// policies: the fee discount is on the fee, the tax on the net fee
	order, err := catalog.Order([]Dependency{{Parameter: 5, Input: 4}, {Parameter: 9, Input: 8}})
	if err != nil {
		t.Fatal(err)
	}
	if got := codes(order); !slices.Equal(got, []string{"AMOUNT", "COUNT", "BALANCE", "FEE", "FEE_DISCOUNT", "CASHBACK", "DISCOUNT", "NET_FEE", "TAX"}) {
		t.Fatalf("order = %v", got)
	}
	// a fee tiered on the tax: TAX comes first, then what reads it
	order, err = catalog.Order([]Dependency{{Parameter: 4, Input: 9}})
	if err != nil {
		t.Fatal(err)
	}
	if got := codes(order); slices.Index(got, "TAX") > slices.Index(got, "FEE") || slices.Index(got, "FEE") > slices.Index(got, "NET_FEE") {
		t.Fatalf("order = %v", got)
	}
}

func TestCatalogRejectsCycles(t *testing.T) {
	catalog, err := NewCatalog(seeded)
	if err != nil {
		t.Fatal(err)
	}
	// the tax on the fee, the fee tiered on NET_FEE... through the tax
	_, err = catalog.Order([]Dependency{{Parameter: 9, Input: 4}, {Parameter: 4, Input: 9}})
	if err == nil || !strings.Contains(err.Error(), "FEE") || !strings.Contains(err.Error(), "TAX") {
		t.Fatalf("err = %v, want a cycle naming FEE and TAX", err)
	}
	if _, err := catalog.Order([]Dependency{{Parameter: 4, Input: 8}}); err == nil {
		t.Fatal("FEE read by NET_FEE cannot be tiered on it")
	}
}

func TestCatalogChecksExpressions(t *testing.T) {
	for name, expression := range map[string]string{
		"unknown":  "FEE - SURCHARGE",
		"external": "BALANCE - AMOUNT",
		"syntax":   "FEE -",
	} {
		values := append(slices.Clone(seeded), Parameter{ID: 10, Code: "BAD", Source: SourceExpr, Expression: ptr(expression)})
		if _, err := NewCatalog(values); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	self := append(slices.Clone(seeded), Parameter{ID: 10, Code: "LOOP", Source: SourceExpr, Expression: ptr("LOOP + 1")})
	catalog, err := NewCatalog(self)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.Order(nil); err == nil {
		t.Fatal("an expression reading itself is a cycle")
	}
}

// storeStub keeps the catalog in memory.
type storeStub struct {
	Store
	values       []Parameter
	dependencies []Dependency
	created      *CreateRequest
}

func (s *storeStub) ListAll(context.Context) ([]Parameter, error) { return slices.Clone(s.values), nil }

func (s *storeStub) ListPolicyDependencies(context.Context, int64) ([]Dependency, error) {
	return s.dependencies, nil
}

func (s *storeStub) Get(_ context.Context, id int64) (Parameter, error) {
	for _, value := range s.values {
		if value.ID == id {
			return value, nil
		}
	}
	return Parameter{}, core.ErrNotFound
}

func (s *storeStub) Create(_ context.Context, request CreateRequest) (Parameter, error) {
	s.created = &request
	return Parameter{ID: 99, Code: request.Code, Source: request.Source}, nil
}

func (s *storeStub) Update(_ context.Context, id int64, _ UpdateRequest) (Parameter, error) {
	return s.Get(context.Background(), id)
}

type cacheStub struct{}

func (*cacheStub) Get(context.Context, string) (string, error) { return "0", nil }
func (*cacheStub) Set(context.Context, string, string) error   { return nil }
func (*cacheStub) SetWithTTL(context.Context, string, string, time.Duration) error {
	return nil
}
func (*cacheStub) TrySet(context.Context, string, string) (bool, error) { return false, nil }
func (*cacheStub) TrySetWithTTL(context.Context, string, string, time.Duration) (bool, error) {
	return false, nil
}
func (*cacheStub) Evict(context.Context, string) (bool, error) { return false, nil }
func (*cacheStub) EvictAll(context.Context) error              { return nil }
func (*cacheStub) Increment(context.Context, string) (int64, error) {
	return 1, nil
}

func newService(store Store) Service {
	return NewService(store, cachecore.NewVersioned(slog.New(slog.NewTextHandler(io.Discard, nil)), &cacheStub{}, "policy-service"))
}

func TestCreateChecksTheCatalogStaysComputable(t *testing.T) {
	for name, test := range map[string]struct {
		request CreateRequest
		ok      bool
	}{
		"net amount":       {CreateRequest{Code: "net_amount", Source: SourceExpr, Expression: ptr("max(AMOUNT - FEE, 0)")}, true},
		"revenue share":    {CreateRequest{Code: "REVENUE_SHARE", Source: SourcePolicy}, true},
		"input":            {CreateRequest{Code: "RATE", Source: SourceInput}, false},
		"expression only":  {CreateRequest{Code: "SURCHARGE", Source: SourcePolicy, Expression: ptr("FEE")}, false},
		"no expression":    {CreateRequest{Code: "NET", Source: SourceExpr}, false},
		"unknown code":     {CreateRequest{Code: "NET", Source: SourceExpr, Expression: ptr("FEE - SURCHARGE")}, false},
		"bad code":         {CreateRequest{Code: "1NET", Source: SourcePolicy}, false},
		"reads itself":     {CreateRequest{Code: "LOOP", Source: SourceExpr, Expression: ptr("LOOP")}, false},
		"policy dependent": {CreateRequest{Code: "LATE_FEE", Source: SourceExpr, Expression: ptr("TAX * 2")}, true},
	} {
		store := &storeStub{values: slices.Clone(seeded)}
		_, err := newService(store).Create(context.Background(), test.request)
		if (err == nil) != test.ok {
			t.Errorf("%s: err = %v, want ok %v", name, err, test.ok)
		}
		if test.ok && (store.created == nil || *store.created.Reported || !*store.created.Active) {
			t.Errorf("%s: defaults = %#v, want reported false, active true", name, store.created)
		}
	}
}

func TestUpdateRejectsACycleThroughPolicies(t *testing.T) {
	// policies: the fee is tiered on NET_FEE's input... the tax on the fee
	store := &storeStub{values: slices.Clone(seeded), dependencies: []Dependency{{Parameter: 9, Input: 4}}}
	reported, active := false, true
	// NET_FEE = TAX: NET_FEE reads TAX, TAX reads FEE, and nothing reads NET_FEE: fine
	if _, err := newService(store).Update(context.Background(), 8, UpdateRequest{Expression: ptr("TAX"), Reported: &reported, Active: &active}); err != nil {
		t.Fatal(err)
	}
	// FEE is tiered on NET_FEE; NET_FEE = TAX is now a cycle
	store.dependencies = append(store.dependencies, Dependency{Parameter: 4, Input: 8})
	if _, err := newService(store).Update(context.Background(), 8, UpdateRequest{Expression: ptr("TAX"), Reported: &reported, Active: &active}); err == nil {
		t.Fatal("want a cycle error")
	}
	// deactivating a parameter an expression reads would break it
	if _, err := newService(store).Update(context.Background(), 5, UpdateRequest{Reported: &reported, Active: ptr(false)}); err == nil {
		t.Fatal("FEE_DISCOUNT is read by DISCOUNT and NET_FEE: want an error")
	}
}

func TestCheckPolicyRejectsACycle(t *testing.T) {
	store := &storeStub{values: slices.Clone(seeded), dependencies: []Dependency{{Parameter: 9, Input: 4}}}
	service := newService(store)
	if err := service.CheckPolicy(context.Background(), 0, []Dependency{{Parameter: 4, Input: 1}}); err != nil {
		t.Fatalf("a fee on the amount: %v", err)
	}
	if err := service.CheckPolicy(context.Background(), 0, []Dependency{{Parameter: 4, Input: 9}}); !errors.Is(err, core.ErrBadRequest) {
		t.Fatalf("a fee tiered on the tax on the fee: err = %v, want a bad request", err)
	}
}
