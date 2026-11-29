package reservation

import (
	"slices"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/zeann3th/policy-service/internal/core/parameter"
	"github.com/zeann3th/policy-service/internal/core/policy"
)

var at = time.Date(2026, time.November, 30, 18, 30, 0, 0, time.UTC)

func d(value string) decimal.Decimal { return decimal.RequireFromString(value) }

func ptr[T any](value T) *T { return &value }

// parameter ids as seeded by the baseline migration, plus two the tests add
// to show a new charge needs no code: REVENUE_SHARE and NET_AMOUNT.
const (
	pAmount int64 = iota + 1
	pCount
	pBalance
	pFee
	pFeeDiscount
	pCashback
	pDiscount
	pNetFee
	pTax
	pRevenueShare
	pNetAmount
)

var seeded = []parameter.Parameter{
	{ID: pAmount, Code: parameter.Amount, Source: parameter.SourceInput},
	{ID: pCount, Code: parameter.Count, Source: parameter.SourceInput},
	{ID: pBalance, Code: "BALANCE", Source: parameter.SourceExternal},
	{ID: pFee, Code: "FEE", Source: parameter.SourcePolicy, Reported: true},
	{ID: pFeeDiscount, Code: "FEE_DISCOUNT", Source: parameter.SourcePolicy},
	{ID: pCashback, Code: "CASHBACK", Source: parameter.SourcePolicy},
	{ID: pDiscount, Code: "DISCOUNT", Source: parameter.SourceExpr, Expression: ptr("min(FEE_DISCOUNT, FEE) + min(CASHBACK, AMOUNT)"), Reported: true},
	{ID: pNetFee, Code: "NET_FEE", Source: parameter.SourceExpr, Expression: ptr("FEE - min(FEE_DISCOUNT, FEE)")},
	{ID: pTax, Code: "TAX", Source: parameter.SourcePolicy, Reported: true},
	{ID: pRevenueShare, Code: "REVENUE_SHARE", Source: parameter.SourcePolicy},
	{ID: pNetAmount, Code: "NET_AMOUNT", Source: parameter.SourceExpr, Expression: ptr("max(AMOUNT - REVENUE_SHARE, 0)")},
}

var catalog = func() parameter.Catalog {
	value, err := parameter.NewCatalog(seeded)
	if err != nil {
		panic(err)
	}
	return value
}()

func run(amount string, policies []policy.Policy, usage map[UsageKey]decimal.Decimal) (PartyResult, []LedgerEntry, error) {
	return evaluate("w", d(amount), policies, catalog, usage, at)
}

// p is a LIMIT measuring measure (0: none), with one detail for every
// amount (id*10, from 0 with no end), picked by AMOUNT.
func p(id int64, measure int64, window policy.WindowType, operator policy.Operator, value string) policy.Policy {
	limit := policy.Policy{ID: id, PolicyTypeID: id, PolicyType: "TYPE", Kind: policy.KindLimit, TransactionType: policy.All, Channel: policy.All, Direction: policy.DirectionOut, WindowType: window, RangeParameterID: pAmount, Details: []policy.Detail{{ID: id * 10, Operator: operator, Value: d(value)}}, IsEnforced: true}
	if measure != 0 {
		limit.MeasureParameterID = ptr(measure)
	}
	return limit
}

// w is a WAIVER of the fee counting COUNT.
func w(id int64, window policy.WindowType, value string) policy.Policy {
	waiver := p(id, pCount, window, "", value)
	waiver.Kind, waiver.ParameterID = policy.KindWaiver, ptr(pFee)
	return waiver
}

// c is a CHARGE adding to target: flat without a base (0), otherwise a
// percentage of it.
func c(id int64, target, base int64, value string) policy.Policy {
	charge := p(id, 0, policy.WindowTransaction, "", value)
	charge.Kind, charge.ParameterID, charge.PolicyType = policy.KindCharge, ptr(target), "TXN_CHARGE"
	charge.Details[0].ValueType = policy.ValueFlat
	if base != 0 {
		charge.Details[0].ValueType, charge.Details[0].BaseParameterID = policy.ValuePercentage, ptr(base)
	}
	return charge
}

// tier is a detail over [from, to), flat without a base; to "" has no end.
func tier(id int64, from, to string, base int64, value string) policy.Detail {
	detail := policy.Detail{ID: id, RangeFrom: d(from), ValueType: policy.ValueFlat, Value: d(value)}
	if base != 0 {
		detail.ValueType, detail.BaseParameterID = policy.ValuePercentage, ptr(base)
	}
	if to != "" {
		detail.RangeTo = ptr(d(to))
	}
	return detail
}

// windowCapped gives a charge a window cap counted in measure.
func windowCapped(value policy.Policy, window policy.WindowType, measure int64, cap string) policy.Policy {
	value.WindowType, value.MeasureParameterID, value.Details[0].Cap = window, ptr(measure), ptr(d(cap))
	return value
}

func charges(result PartyResult) map[string]string {
	totals := map[string]string{}
	for _, charge := range result.Charges {
		totals[charge.Parameter] = charge.Amount.String()
	}
	return totals
}

func equalMaps(got, want map[string]string) bool {
	if len(got) != len(want) {
		return false
	}
	for key, value := range want {
		if got[key] != value {
			return false
		}
	}
	return true
}

func TestWindowStartUsesUTCCalendar(t *testing.T) {
	for window, want := range map[policy.WindowType]string{
		policy.WindowDaily:    "2026-11-30",
		policy.WindowMonthly:  "2026-11-01",
		policy.WindowLifetime: "1970-01-01",
	} {
		// 01:30 on Dec 1 in UTC+7 still counts toward Nov 30 in UTC
		if got := windowStart(window, at).Format(time.DateOnly); got != want {
			t.Errorf("windowStart(%s) = %s, want %s", window, got, want)
		}
	}
}

func TestEveryKindHasOneBehaviour(t *testing.T) {
	var got []policy.Kind
	for _, value := range kinds.order {
		got = append(got, value.kind())
	}
	if want := policy.Kinds(); !slices.Equal(got, want) {
		t.Fatalf("kinds = %v, want %v", got, want)
	}
}

func TestRegistryRejectsDuplicateKind(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("registering a kind twice must panic")
		}
	}()
	newRegistry(limitKind, limitKind)
}

func TestEngineSkipsConfigOnlyAndUnknownPolicies(t *testing.T) {
	// config only: not enforced (balance limits for accounting)
	balance := p(1, pBalance, policy.WindowTransaction, policy.OpGTE, "1000000")
	balance.IsEnforced = false
	// enforced, but measuring what the engine never computes: does nothing
	unmeasured := p(2, pBalance, policy.WindowTransaction, policy.OpGTE, "1000000")
	unknownKind := c(3, pFee, 0, "1")
	unknownKind.Kind = "REVENUE_SHARE"
	outside := c(4, 99, 0, "1") // a parameter not in the catalog (inactive)
	fee := c(5, pFee, 0, "1100")

	result, entries, err := run("1", []policy.Policy{balance, unmeasured, unknownKind, outside, fee}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.AppliedPolicies) != 1 || result.AppliedPolicies[0].PolicyID != 5 || len(entries) != 0 || result.Violated() {
		t.Fatalf("only the fee may reach the engine: %#v", result.AppliedPolicies)
	}
	// DISCOUNT reads FEE, so it is reported (0) with it
	if want := map[string]string{"FEE": "1100", "DISCOUNT": "0"}; !equalMaps(charges(result), want) {
		t.Fatalf("charges = %v, want %v", charges(result), want)
	}
}

func TestEvaluateLimits(t *testing.T) {
	daily := p(1, pAmount, policy.WindowDaily, policy.OpLTE, "1000")
	single := p(2, pAmount, policy.WindowTransaction, policy.OpLTE, "500")
	usage := map[UsageKey]decimal.Decimal{usageKey("w", daily, at): d("700")}

	result, entries, err := run("400", []policy.Policy{daily, single}, usage)
	if err != nil {
		t.Fatal(err)
	}
	if got := result.AppliedPolicies[0].Usage; got == nil || !got.Equal(d("1100")) {
		t.Fatalf("projected usage = %v", got)
	}
	if !result.Violated() || !result.AppliedPolicies[0].Violated || result.AppliedPolicies[1].Violated {
		t.Fatal("700 + 400 must violate only the daily 1000 limit")
	}
	if len(entries) != 1 || !entries[0].Delta.Equal(d("400")) || entries[0].EntryType != EntryReserve || *entries[0].PolicyID != 1 || entries[0].ParameterID != pAmount {
		t.Fatalf("entries = %#v", entries)
	}
	if result.AppliedPolicies[0].Measure != parameter.Amount {
		t.Fatalf("measure = %q, want the code", result.AppliedPolicies[0].Measure)
	}

	result, _, err = run("600", []policy.Policy{single}, nil)
	if err != nil || !result.Violated() {
		t.Fatalf("600 must violate the single 500 limit: %#v, %v", result, err)
	}
}

func TestEvaluateCountLimitCountsTransactions(t *testing.T) {
	count := p(1, pCount, policy.WindowDaily, policy.OpLTE, "2")
	amount := p(1, pAmount, policy.WindowDaily, policy.OpLTE, "1000000")
	usage := map[UsageKey]decimal.Decimal{usageKey("w", count, at): d("2"), usageKey("w", amount, at): d("10")}
	result, entries, err := run("500", []policy.Policy{count, amount}, usage)
	if err != nil {
		t.Fatal(err)
	}
	if !result.AppliedPolicies[0].Violated || result.AppliedPolicies[1].Violated {
		t.Fatalf("the 3rd transaction must violate only the count limit: %#v", result.AppliedPolicies)
	}
	// same type and scope, different measure: separate usage rows
	if len(entries) != 2 || entries[0].UsageKey == entries[1].UsageKey || !entries[0].Delta.Equal(d("1")) || !entries[1].Delta.Equal(d("500")) {
		t.Fatalf("entries = %#v", entries)
	}
}

func TestEvaluateWaiverFeeDiscountTax(t *testing.T) {
	fee := c(1, pFee, 0, "1000")
	percentFee := c(2, pFee, pAmount, "1")
	discount := c(3, pFeeDiscount, pFee, "10")
	tax := c(4, pTax, pNetFee, "10")
	waiver := w(5, policy.WindowMonthly, "3")
	// any input order: parameters run in dependency order
	all := []policy.Policy{tax, discount, fee, percentFee, waiver}

	// 4th transaction this month: the waiver is used up
	usage := map[UsageKey]decimal.Decimal{usageKey("w", waiver, at): d("3")}
	result, entries, err := run("100000", all, usage)
	if err != nil {
		t.Fatal(err)
	}
	// fee 1000 + 1% of 100000 = 2000; discount 10% = 200 off; tax 10% of 1800 = 180
	want := map[string]string{"FEE": "2000", "DISCOUNT": "200", "TAX": "180"}
	if got := charges(result); !equalMaps(got, want) {
		t.Fatalf("charges = %v, want %v", got, want)
	}
	if order := []string{result.Charges[0].Parameter, result.Charges[1].Parameter, result.Charges[2].Parameter}; !slices.Equal(order, []string{"FEE", "DISCOUNT", "TAX"}) {
		t.Fatalf("charges order = %v", order)
	}
	if len(entries) != 1 || !entries[0].Delta.Equal(d("1")) || entries[0].Operator != nil {
		t.Fatalf("waiver must count one transaction: %#v", entries)
	}

	// 1st transaction this month: the fee is waived, so is everything on it
	result, _, err = run("100000", all, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"FEE": "0", "DISCOUNT": "0", "TAX": "0"}; !equalMaps(charges(result), want) {
		t.Fatalf("waived charges = %v", charges(result))
	}
}

func TestEveryWaiverMustHaveRoom(t *testing.T) {
	// 5 free a day for everything, 3 of them for TI0001 (transaction type ALL here)
	all := w(1, policy.WindowDaily, "5")
	ti := w(2, policy.WindowDaily, "3")
	ti.PolicyTypeID = 3 // a different usage key from all
	fee := c(4, pFee, 0, "1100")
	for name, test := range map[string]struct {
		used   map[*policy.Policy]string
		waived [2]bool
		fee    string
	}{
		"both have room": {used: map[*policy.Policy]string{&all: "2", &ti: "2"}, waived: [2]bool{true, true}, fee: "0"},
		"TI0001 used up": {used: map[*policy.Policy]string{&all: "3", &ti: "3"}, waived: [2]bool{true, false}, fee: "1100"},
		"daily used up":  {used: map[*policy.Policy]string{&all: "5", &ti: "1"}, waived: [2]bool{false, true}, fee: "1100"},
	} {
		usage := map[UsageKey]decimal.Decimal{}
		for value, used := range test.used {
			usage[usageKey("w", *value, at)] = d(used)
		}
		result, _, err := run("100000", []policy.Policy{all, ti, fee}, usage)
		if err != nil {
			t.Fatal(err)
		}
		got := [2]bool{*result.AppliedPolicies[0].Waived, *result.AppliedPolicies[1].Waived}
		if got != test.waived || charges(result)["FEE"] != test.fee || result.Violated() {
			t.Errorf("%s: waived = %v, fee = %s, violated = %v; want %v, %s, false", name, got, charges(result)["FEE"], result.Violated(), test.waived, test.fee)
		}
		if result.AppliedPolicies[2].Waived != nil {
			t.Errorf("%s: a charge has no waived flag", name)
		}
	}
}

func TestEvaluateChargesUseTheirBase(t *testing.T) {
	fee := c(1, pFee, pAmount, "1")
	feeDiscount := c(2, pFeeDiscount, pFee, "50")
	cashback := c(3, pCashback, pAmount, "2")
	for name, test := range map[string]struct {
		tax  policy.Policy
		want string
	}{
		// fee 1% of 100000 = 1000; fee discount 50% = 500; cashback 2% of 100000 = 2000
		"tax on net fee": {tax: c(4, pTax, pNetFee, "10"), want: "50"},
		"tax on fee":     {tax: c(4, pTax, pFee, "10"), want: "100"},
		"tax on amount":  {tax: c(4, pTax, pAmount, "10"), want: "10000"},
		"flat tax":       {tax: c(4, pTax, 0, "10"), want: "10"},
	} {
		result, _, err := run("100000", []policy.Policy{fee, feeDiscount, cashback, test.tax}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if want := map[string]string{"FEE": "1000", "DISCOUNT": "2500", "TAX": test.want}; !equalMaps(charges(result), want) {
			t.Errorf("%s: charges = %v, want %v", name, charges(result), want)
		}
	}
}

func TestDiscountsAreCappedByTheirExpression(t *testing.T) {
	fee := c(1, pFee, 0, "100")
	feeDiscount := c(2, pFeeDiscount, pFee, "300")
	flatDiscount := c(3, pFeeDiscount, 0, "50")
	cashback := c(4, pCashback, pAmount, "150")
	result, _, err := run("1000", []policy.Policy{fee, feeDiscount, flatDiscount, cashback}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// min(FEE_DISCOUNT 350, FEE 100) + min(CASHBACK 1500, AMOUNT 1000)
	if got := charges(result)["DISCOUNT"]; got != "1100" {
		t.Fatalf("discount = %s, want 1100", got)
	}
	// each line reports its own charge
	if got := result.AppliedPolicies[1].Charge; got == nil || got.String() != "300" {
		t.Fatalf("fee discount line = %v, want 300", got)
	}
}

func TestEvaluateCapsChargesPerWindow(t *testing.T) {
	// 0.5% fee, at most 1,000 charged per day (counted in FEE: what it
	// charged); 800 charged already today
	fee := windowCapped(c(1, pFee, pAmount, "0.5"), policy.WindowDaily, pFee, "1000")
	usage := map[UsageKey]decimal.Decimal{usageKey("w", fee, at): d("800")}
	result, entries, err := run("100000", []policy.Policy{fee}, usage)
	if err != nil {
		t.Fatal(err)
	}
	if got := charges(result)["FEE"]; got != "200" {
		t.Fatalf("fee = %s, want the 200 left of the daily cap", got)
	}
	if len(entries) != 1 || !entries[0].Delta.Equal(d("200")) || !entries[0].LimitValue.Equal(d("1000")) {
		t.Fatalf("entries = %#v", entries)
	}

	// cashback on the first 2 payments a month only (cap counted in COUNT)
	cashback := windowCapped(c(2, pCashback, pAmount, "1"), policy.WindowMonthly, pCount, "2")
	for used, want := range map[string]string{"1": "1000", "2": "0"} {
		usage := map[UsageKey]decimal.Decimal{usageKey("w", cashback, at): d(used)}
		result, entries, err := run("100000", []policy.Policy{cashback}, usage)
		if err != nil {
			t.Fatal(err)
		}
		if got := charges(result)["DISCOUNT"]; got != want {
			t.Errorf("after %s cashbacks: discount = %s, want %s", used, got, want)
		}
		if wantEntries := map[string]int{"1": 1, "2": 0}[used]; len(entries) != wantEntries {
			t.Errorf("after %s cashbacks: %d entries, want %d", used, len(entries), wantEntries)
		}
	}
}

func TestEvaluateCapsChargesPerTransaction(t *testing.T) {
	// 1% fee, at most 50,000 per transaction; 10% off the fee, at most 3,000
	fee := c(1, pFee, pAmount, "1")
	fee.Details[0].Cap = ptr(d("50000"))
	discount := c(2, pFeeDiscount, pFee, "10")
	discount.Details[0].Cap = ptr(d("3000"))
	for amount, want := range map[string]map[string]string{
		"1000000":  {"FEE": "10000", "DISCOUNT": "1000"}, // under both caps
		"10000000": {"FEE": "50000", "DISCOUNT": "3000"}, // 100,000 fee capped; 5,000 discount capped
	} {
		result, entries, err := run(amount, []policy.Policy{fee, discount}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := charges(result); !equalMaps(got, want) {
			t.Errorf("amount %s: charges = %v, want %v", amount, got, want)
		}
		if len(entries) != 0 || result.AppliedPolicies[0].Usage != nil {
			t.Errorf("amount %s: a per-transaction cap keeps no usage, got %#v", amount, entries)
		}
	}
}

func TestEvaluateTransactionWaiverAlwaysWaives(t *testing.T) {
	result, entries, err := run("100000", []policy.Policy{w(1, policy.WindowTransaction, "1"), c(2, pFee, 0, "1100")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := charges(result)["FEE"]; got != "0" || len(entries) != 0 {
		t.Fatalf("fee = %s, entries = %#v; want waived and nothing recorded", got, entries)
	}
}

func TestChargesAreNeverNegative(t *testing.T) {
	all := []policy.Policy{c(1, pFee, 0, "1000"), c(2, pFeeDiscount, pFee, "10"), c(3, pCashback, pAmount, "1"), c(4, pTax, pNetFee, "10")}
	result, _, err := run("100000", all, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, charge := range result.Charges {
		if charge.Amount.IsNegative() {
			t.Errorf("%s = %s, want >= 0", charge.Parameter, charge.Amount)
		}
	}
	for _, applied := range result.AppliedPolicies {
		if applied.Charge != nil && applied.Charge.IsNegative() {
			t.Errorf("policy %d line = %s, want >= 0", applied.PolicyID, applied.Charge)
		}
	}
}

func TestEachAppliedPolicySaysWhetherItIsViolated(t *testing.T) {
	min := p(1, pAmount, policy.WindowTransaction, policy.OpGTE, "10000")
	max := p(2, pAmount, policy.WindowTransaction, policy.OpLTE, "50000000")
	for amount, want := range map[string][2]bool{"100": {true, false}, "20000": {false, false}} {
		result, _, err := run(amount, []policy.Policy{min, max}, nil)
		if err != nil {
			t.Fatal(err)
		}
		got := [2]bool{result.AppliedPolicies[0].Violated, result.AppliedPolicies[1].Violated}
		if got != want || result.Violated() != (want[0] || want[1]) {
			t.Errorf("amount %s: violated = %v (side %v), want %v", amount, got, result.Violated(), want)
		}
	}
}

func TestEachTransactionTakesTheDetailItsRangeHolds(t *testing.T) {
	// 100 to 1000: no fee; from 1000: 10% of the amount, at most 500
	fee := c(1, pFee, 0, "0")
	paid := tier(12, "1000", "", pAmount, "10")
	paid.Cap = ptr(d("500"))
	fee.Details = []policy.Detail{tier(11, "100", "1000", 0, "0"), paid}
	for amount, want := range map[string]struct {
		detail int64 // 0: no detail holds the amount
		fee    string
	}{
		"50":    {0, ""},
		"100":   {11, "0"},
		"999":   {11, "0"},
		"1000":  {12, "100"}, // range_to is exclusive
		"2000":  {12, "200"},
		"10000": {12, "500"}, // the whole amount is priced by its tier, then capped
	} {
		result, _, err := run(amount, []policy.Policy{fee}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if want.detail == 0 {
			if len(result.AppliedPolicies) != 0 || len(result.Charges) != 0 {
				t.Errorf("amount %s: no detail holds it, got %#v", amount, result)
			}
			continue
		}
		if len(result.AppliedPolicies) != 1 || result.AppliedPolicies[0].DetailID != want.detail || charges(result)["FEE"] != want.fee {
			t.Errorf("amount %s: applied = %#v, fee = %s; want detail %d, fee %s", amount, result.AppliedPolicies, charges(result)["FEE"], want.detail, want.fee)
		}
	}
}

func TestTaxTieredOnTheFee(t *testing.T) {
	// tax 5% of the fee under 1000, 10% from 1000
	tax := c(2, pTax, pFee, "0")
	tax.RangeParameterID = pFee
	tax.Details = []policy.Detail{tier(21, "0", "1000", pFee, "5"), tier(22, "1000", "", pFee, "10")}
	for feeValue, want := range map[string]string{"500": "25", "2000": "200"} {
		result, _, err := run("100000", []policy.Policy{c(1, pFee, 0, feeValue), tax}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := charges(result)["TAX"]; got != want {
			t.Errorf("fee %s: tax = %s, want %s", feeValue, got, want)
		}
		if result.AppliedPolicies[1].RangeParameter != "FEE" {
			t.Errorf("range parameter = %q, want FEE", result.AppliedPolicies[1].RangeParameter)
		}
	}
}

func TestNewParametersNeedNoCode(t *testing.T) {
	// a 10% revenue share; a daily limit and its usage on the amount net of it
	share := c(1, pRevenueShare, pAmount, "10")
	daily := p(2, pNetAmount, policy.WindowDaily, policy.OpLTE, "1000")
	usage := map[UsageKey]decimal.Decimal{usageKey("w", daily, at): d("500")}
	result, entries, err := run("600", []policy.Policy{daily, share}, usage)
	if err != nil {
		t.Fatal(err)
	}
	// net 540: 500 + 540 > 1000; REVENUE_SHARE is not reported
	if !result.Violated() || len(result.Charges) != 0 {
		t.Fatalf("violated = %v, charges = %v; want the net daily limit broken, nothing reported", result.Violated(), result.Charges)
	}
	if len(entries) != 1 || !entries[0].Delta.Equal(d("540")) || entries[0].ParameterID != pNetAmount {
		t.Fatalf("usage must add the net amount: %#v", entries)
	}
}

func TestEvaluateRejectsADependencyCycle(t *testing.T) {
	// a fee picked by the tax while the tax is on the fee
	fee := c(1, pFee, 0, "1")
	fee.RangeParameterID = pTax
	if _, _, err := run("100", []policy.Policy{fee, c(2, pTax, pFee, "10")}, nil); err == nil {
		t.Fatal("want a cycle error")
	}
}

func TestRulesCheckWhatEachKindTakes(t *testing.T) {
	ref := func(code string, source parameter.Source) policy.Ref { return policy.Ref{Code: code, Source: source} }
	var (
		amount   = ref(parameter.Amount, parameter.SourceInput)
		count    = ref(parameter.Count, parameter.SourceInput)
		balance  = ref("BALANCE", parameter.SourceExternal)
		fee      = ref("FEE", parameter.SourcePolicy)
		netFee   = ref("NET_FEE", parameter.SourceExpr)
		none     = policy.Ref{}
		capValue = d("50000")
		negative = d("-10")
	)
	spec := func(kind policy.Kind, target, measure, base policy.Ref, operator policy.Operator, window policy.WindowType) policy.Spec {
		value := policy.Spec{Kind: kind, Parameter: target, Measure: measure, Range: amount, Base: base, Operator: operator, Window: window, Value: d("1")}
		if kind == policy.KindCharge {
			value.ValueType = policy.ValueFlat
			if base.Set() {
				value.ValueType = policy.ValuePercentage
			}
		}
		return value
	}
	with := func(value policy.Spec, change func(*policy.Spec)) policy.Spec { change(&value); return value }
	limit := spec(policy.KindLimit, none, amount, none, policy.OpLTE, policy.WindowDaily)
	waiver := spec(policy.KindWaiver, fee, count, none, "", policy.WindowMonthly)
	flatFee := spec(policy.KindCharge, fee, none, none, "", policy.WindowTransaction)
	for name, test := range map[string]struct {
		spec policy.Spec
		ok   bool
	}{
		"daily amount limit":      {limit, true},
		"balance limit":           {spec(policy.KindLimit, none, balance, none, policy.OpGTE, policy.WindowTransaction), true},
		"limit without measure":   {with(limit, func(s *policy.Spec) { s.Measure = none }), false},
		"limit without operator":  {with(limit, func(s *policy.Spec) { s.Operator = "" }), false},
		"limit with base":         {with(limit, func(s *policy.Spec) { s.Base = amount }), false},
		"limit with parameter":    {with(limit, func(s *policy.Spec) { s.Parameter = fee }), false},
		"limit with cap":          {with(limit, func(s *policy.Spec) { s.Cap = &capValue }), false},
		"limit with value type":   {with(limit, func(s *policy.Spec) { s.ValueType = policy.ValueFlat }), false},
		"limit on an expression":  {with(limit, func(s *policy.Spec) { s.Measure = netFee }), true},
		"monthly count waiver":    {waiver, true},
		"waiver with operator":    {with(waiver, func(s *policy.Spec) { s.Operator = policy.OpLT }), false},
		"waiver of an expression": {with(waiver, func(s *policy.Spec) { s.Parameter = netFee }), false},
		"waiver counting balance": {with(waiver, func(s *policy.Spec) { s.Measure = balance }), false},
		"waiver with cap":         {with(waiver, func(s *policy.Spec) { s.Cap = &capValue }), false},
		"flat fee":                {flatFee, true},
		"fee on the amount":       {spec(policy.KindCharge, fee, none, amount, "", policy.WindowTransaction), true},
		"tax on net fee":          {spec(policy.KindCharge, ref("TAX", parameter.SourcePolicy), none, netFee, "", policy.WindowTransaction), true},
		"charge on balance":       {spec(policy.KindCharge, fee, none, balance, "", policy.WindowTransaction), false},
		"charge into expression":  {with(flatFee, func(s *policy.Spec) { s.Parameter = netFee }), false},
		"charge with operator":    {with(flatFee, func(s *policy.Spec) { s.Operator = policy.OpEQ }), false},
		"charge without type":     {with(flatFee, func(s *policy.Spec) { s.ValueType = "" }), false},
		"flat with a base":        {with(flatFee, func(s *policy.Spec) { s.Base = amount }), false},
		"percentage of nothing":   {with(flatFee, func(s *policy.Spec) { s.ValueType = policy.ValuePercentage }), false},
		"unknown value type":      {with(flatFee, func(s *policy.Spec) { s.ValueType = "RATIO" }), false},
		"daily capped fee":        {with(flatFee, func(s *policy.Spec) { s.Window, s.Measure, s.Cap = policy.WindowDaily, fee, &capValue }), true},
		"daily count capped":      {with(flatFee, func(s *policy.Spec) { s.Window, s.Measure, s.Cap = policy.WindowDaily, count, &capValue }), true},
		"window without cap":      {with(flatFee, func(s *policy.Spec) { s.Window, s.Measure = policy.WindowDaily, fee }), false},
		"window without measure":  {with(flatFee, func(s *policy.Spec) { s.Window, s.Cap = policy.WindowDaily, &capValue }), false},
		"window cap on balance":   {with(flatFee, func(s *policy.Spec) { s.Window, s.Measure, s.Cap = policy.WindowDaily, balance, &capValue }), false},
		"per-transaction cap":     {with(flatFee, func(s *policy.Spec) { s.Cap = &capValue }), true},
		"per-transaction measure": {with(flatFee, func(s *policy.Spec) { s.Measure, s.Cap = fee, &capValue }), false},
		"negative value":          {with(flatFee, func(s *policy.Spec) { s.Value = negative }), false},
		"negative cap":            {with(flatFee, func(s *policy.Spec) { s.Cap = &negative }), false},
		"ranged on the fee":       {with(flatFee, func(s *policy.Spec) { s.Range = fee }), true},
		"ranged on balance":       {with(flatFee, func(s *policy.Spec) { s.Range = balance }), false},
		"no range":                {with(flatFee, func(s *policy.Spec) { s.Range = none }), false},
		"unknown operator":        {with(limit, func(s *policy.Spec) { s.Operator = "ABOUT" }), false},
		"unknown window":          {with(limit, func(s *policy.Spec) { s.Window = "WEEKLY" }), false},
		"FEE is no kind now":      {with(flatFee, func(s *policy.Spec) { s.Kind = "FEE" }), false},
	} {
		if err := NewRules().Check(test.spec); (err == nil) != test.ok {
			t.Errorf("%s: err = %v, want ok %v", name, err, test.ok)
		}
	}
}

func TestRulesCheckWhatEachTypeActsOn(t *testing.T) {
	fee := policy.Ref{Code: "FEE", Source: parameter.SourcePolicy}
	expression := policy.Ref{Code: "NET_FEE", Source: parameter.SourceExpr}
	for name, test := range map[string]struct {
		kind      policy.Kind
		parameter policy.Ref
		ok        bool
	}{
		"limit on nothing":       {policy.KindLimit, policy.Ref{}, true},
		"limit on a parameter":   {policy.KindLimit, fee, false},
		"waiver of the fee":      {policy.KindWaiver, fee, true},
		"waiver of nothing":      {policy.KindWaiver, policy.Ref{}, false},
		"charge into the fee":    {policy.KindCharge, fee, true},
		"charge into expression": {policy.KindCharge, expression, false},
		"unknown kind":           {"TAX", fee, false},
	} {
		if err := NewRules().CheckType(test.kind, test.parameter); (err == nil) != test.ok {
			t.Errorf("%s: err = %v, want ok %v", name, err, test.ok)
		}
	}
}
