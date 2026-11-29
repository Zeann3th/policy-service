package policy

import (
	"slices"
	"testing"
	"time"

	cachecore "github.com/zeann3th/policy-service/internal/core/cache"

	"github.com/shopspring/decimal"
)

// one is a policy's only detail: value for every amount.
func one(value int64) []Detail {
	return []Detail{{Value: decimal.NewFromInt(value)}}
}

func valueOf(v Policy) decimal.Decimal { return v.Details[0].Value }

func TestMergePoliciesOverridesOnlyExactSelector(t *testing.T) {
	system := []Policy{
		{PolicyTypeID: 1, TransactionType: All, Channel: All, Direction: DirectionAll, Details: one(100)},
		{PolicyTypeID: 1, TransactionType: All, Channel: All, Direction: DirectionOut, WindowType: WindowDaily, Details: one(200)},
		{PolicyTypeID: 1, TransactionType: All, Channel: All, Direction: DirectionOut, WindowType: WindowMonthly, Details: one(300)},
	}
	custom := []CustomPolicy{
		{PolicyTypeID: 1, TransactionType: All, Channel: All, Direction: DirectionOut, WindowType: WindowDaily, RangeParameterID: 1, Details: one(50)},
		{PolicyTypeID: 1, TransactionType: "TRANSFER", Channel: All, Direction: DirectionOut, WindowType: WindowTransaction, Details: one(25)},
	}

	got := mergePolicies(system, custom)

	if len(got) != 4 {
		t.Fatalf("len = %d, want 4", len(got))
	}
	if !valueOf(got[0]).Equal(decimal.NewFromInt(100)) || got[0].Source != SourceSystem {
		t.Fatalf("ALL direction changed: %#v", got[0])
	}
	if !valueOf(got[1]).Equal(decimal.NewFromInt(50)) || got[1].Source != SourceCustom || got[1].WindowType != WindowDaily || got[1].RangeParameterID != 1 {
		t.Fatalf("OUT direction not overridden: %#v", got[1])
	}
	if !valueOf(got[2]).Equal(decimal.NewFromInt(300)) || got[2].WindowType != WindowMonthly || got[2].Source != SourceSystem {
		t.Fatalf("monthly policy changed: %#v", got[2])
	}
	if got[3].TransactionType != "TRANSFER" || got[3].Source != SourceCustom || got[3].WindowType != WindowTransaction {
		t.Fatalf("specific selector not appended: %#v", got[3])
	}
}

func TestFilterPoliciesKeepsGlobalAndMatchingTransaction(t *testing.T) {
	values := []Policy{{TransactionType: All}, {TransactionType: "TRANSFER"}, {TransactionType: "PAYMENT"}}
	got := filterPoliciesByTransactionType(values, "TRANSFER")
	if len(got) != 2 || got[0].TransactionType != All || got[1].TransactionType != "TRANSFER" {
		t.Fatalf("filtered = %#v", got)
	}
}

func TestPolicyResponseIncludesWindowType(t *testing.T) {
	for _, test := range []struct {
		input WindowType
		want  WindowType
	}{
		{input: WindowDaily, want: WindowDaily},
		{input: "", want: WindowTransaction},
	} {
		response := policyResponse(Policy{WindowType: test.input})
		if response.WindowType != test.want {
			t.Fatalf("policyResponse(%q).windowType = %q, want %q", test.input, response.WindowType, test.want)
		}
	}
}

func TestCacheTTLStopsAtNextEffectiveBoundary(t *testing.T) {
	now := time.Date(2026, time.November, 23, 10, 0, 0, 0, time.UTC)
	at := func(d time.Duration) *time.Time { value := now.Add(d); return &value }
	for _, test := range []struct {
		name      string
		policies  []Policy
		nextStart *time.Time
		want      time.Duration
	}{
		{name: "no boundary", policies: []Policy{{}}, want: cachecore.TTL},
		{name: "boundary after TTL", nextStart: at(time.Hour), want: cachecore.TTL},
		{name: "next start", nextStart: at(5 * time.Minute), want: 5 * time.Minute},
		{name: "earliest end", policies: []Policy{{EffectiveTo: at(3 * time.Minute)}, {EffectiveTo: at(7 * time.Minute)}}, nextStart: at(5 * time.Minute), want: 3 * time.Minute},
	} {
		if got := cacheTTL(test.policies, test.nextStart, now); got != test.want {
			t.Errorf("%s: ttl = %s, want %s", test.name, got, test.want)
		}
	}
}

func TestDetailCoversItsRange(t *testing.T) {
	to := decimal.NewFromInt(1000)
	tiered := Policy{Details: []Detail{
		{ID: 1, RangeFrom: decimal.NewFromInt(100), RangeTo: &to},
		{ID: 2, RangeFrom: decimal.NewFromInt(1000)},
	}}
	for x, want := range map[int64]int64{50: 0, 100: 1, 999: 1, 1000: 2, 1000000: 2} {
		detail, ok := tiered.Detail(decimal.NewFromInt(x))
		if got := map[bool]int64{true: detail.ID}[ok]; got != want {
			t.Errorf("Detail(%d) = %d, want %d (0: none)", x, got, want)
		}
	}
}

func TestSortDetailsChecksTheRanges(t *testing.T) {
	n := func(value int64) *decimal.Decimal { result := decimal.NewFromInt(value); return &result }
	detail := func(from int64, to *decimal.Decimal) DetailRequest {
		return DetailRequest{RangeFrom: decimal.NewFromInt(from), RangeTo: to, Value: n(1)}
	}
	for name, test := range map[string]struct {
		details []DetailRequest
		ok      bool
	}{
		"one for every amount": {[]DetailRequest{detail(0, nil)}, true},
		"tiers out of order":   {[]DetailRequest{detail(1000, nil), detail(100, n(1000))}, true},
		"gap between tiers":    {[]DetailRequest{detail(100, n(900)), detail(1000, nil)}, true},
		"none":                 {nil, false},
		"overlap":              {[]DetailRequest{detail(0, n(1000)), detail(500, nil)}, false},
		"open end then more":   {[]DetailRequest{detail(0, nil), detail(500, nil)}, false},
		"same start":           {[]DetailRequest{detail(0, n(10)), detail(0, n(20))}, false},
		"empty range":          {[]DetailRequest{detail(10, n(10))}, false},
		"negative start":       {[]DetailRequest{detail(-1, nil)}, false},
		"no value":             {[]DetailRequest{{}}, false},
	} {
		err := sortDetails(test.details)
		if (err == nil) != test.ok {
			t.Errorf("%s: err = %v, want ok %v", name, err, test.ok)
		}
		if test.ok && !slices.IsSortedFunc(test.details, func(a, b DetailRequest) int { return a.RangeFrom.Cmp(b.RangeFrom) }) {
			t.Errorf("%s: details not sorted", name)
		}
	}
}

func TestOperatorSatisfied(t *testing.T) {
	ten, five := decimal.NewFromInt(10), decimal.NewFromInt(5)
	for operator, want := range map[Operator][2]bool{ // {10 vs 5, 5 vs 5}
		OpEQ:  {false, true},
		OpNEQ: {true, false},
		OpGT:  {true, false},
		OpGTE: {true, true},
		OpLT:  {false, false},
		OpLTE: {false, true},
	} {
		if got := [2]bool{operator.Satisfied(ten, five), operator.Satisfied(five, five)}; got != want {
			t.Errorf("%s: got %v, want %v", operator, got, want)
		}
	}
	if Operator("ABOUT").Satisfied(five, five) || Operator("ABOUT").Valid() {
		t.Error("an unknown operator must be invalid and never satisfied")
	}
	if len(Operators()) != len(comparisons) {
		t.Error("every operator needs a comparison")
	}
}
