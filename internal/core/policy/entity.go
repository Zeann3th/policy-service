package policy

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/shopspring/decimal"
	"github.com/zeann3th/policy-service/internal/core/parameter"
)

const All = "ALL"

// Kind is the behaviour of a policy type's policies. Kinds are generic:
// what they act on is the type's parameter, so a new fee, discount or tax
// is data (a parameter and a type), not code.
type Kind string

const (
	KindLimit  Kind = "LIMIT"  // blocks a transaction whose measure breaks a bound
	KindWaiver Kind = "WAIVER" // sets its parameter to 0 while every waiver of it has room
	KindCharge Kind = "CHARGE" // adds its lines to its parameter
)

var kinds = []Kind{KindLimit, KindWaiver, KindCharge}

func (k Kind) Valid() bool {
	return slices.Contains(kinds, k)
}

// Kinds returns every kind.
func Kinds() []Kind {
	return slices.Clone(kinds)
}

// ValueType is how a charge detail reads its value.
type ValueType string

const (
	ValueFlat       ValueType = "FLAT"       // value is the amount charged
	ValuePercentage ValueType = "PERCENTAGE" // value is a percentage of the detail's base
)

var valueTypes = []ValueType{ValueFlat, ValuePercentage}

func (v ValueType) Valid() bool {
	return slices.Contains(valueTypes, v)
}

// ValueTypes returns every value type.
func ValueTypes() []ValueType {
	return slices.Clone(valueTypes)
}

// Ref is a parameter a policy refers to, resolved from the catalog; the
// zero Ref is none.
type Ref struct {
	Code   string
	Source parameter.Source
}

func (r Ref) Set() bool { return r.Code != "" }

// Spec is how one detail of a policy reads its value, with the policy
// fields that decide it. The kind decides which fields it takes and checks
// them (Rules).
type Spec struct {
	Kind      Kind
	Parameter Ref // the type's: what a WAIVER waives, what a CHARGE adds to
	Measure   Ref
	Window    WindowType
	Range     Ref
	ValueType ValueType
	Base      Ref
	Operator  Operator
	Value     decimal.Decimal
	Cap       *decimal.Decimal
}

// Rules checks what each kind takes. It is implemented next to the engine
// that evaluates the kinds.
type Rules interface {
	// CheckType checks the parameter a type of kind acts on.
	CheckType(kind Kind, parameter Ref) error
	// Check checks one detail of a policy.
	Check(Spec) error
}

type WindowType string

const (
	WindowTransaction WindowType = "TRANSACTION" // this transaction alone; nothing accumulates
	WindowDaily       WindowType = "DAILY"
	WindowMonthly     WindowType = "MONTHLY"
	WindowLifetime    WindowType = "LIFETIME"
)

var windows = []WindowType{WindowTransaction, WindowDaily, WindowMonthly, WindowLifetime}

func (w WindowType) Valid() bool {
	return slices.Contains(windows, w)
}

// Windows returns every window, shortest first.
func Windows() []WindowType {
	return slices.Clone(windows)
}

type Direction string

const (
	DirectionAll Direction = "ALL"
	DirectionOut Direction = "OUT"
	DirectionIn  Direction = "IN"
)

var directions = []Direction{DirectionAll, DirectionOut, DirectionIn}

func (d Direction) Valid() bool {
	return slices.Contains(directions, d)
}

type Operator string

const (
	OpEQ  Operator = "EQ"
	OpNEQ Operator = "NEQ"
	OpGT  Operator = "GT"
	OpGTE Operator = "GTE"
	OpLT  Operator = "LT"
	OpLTE Operator = "LTE"
)

var operators = []Operator{OpEQ, OpNEQ, OpGT, OpGTE, OpLT, OpLTE}

// comparisons is how each operator compares the actual value to the bound.
var comparisons = map[Operator]func(actual, bound decimal.Decimal) bool{
	OpEQ:  decimal.Decimal.Equal,
	OpNEQ: func(actual, bound decimal.Decimal) bool { return !actual.Equal(bound) },
	OpGT:  decimal.Decimal.GreaterThan,
	OpGTE: decimal.Decimal.GreaterThanOrEqual,
	OpLT:  decimal.Decimal.LessThan,
	OpLTE: decimal.Decimal.LessThanOrEqual,
}

func (o Operator) Valid() bool {
	_, ok := comparisons[o]
	return ok
}

// Operators returns every operator.
func Operators() []Operator {
	return slices.Clone(operators)
}

// Satisfied reports whether actual compares to bound as the operator says;
// an unknown operator is never satisfied.
func (o Operator) Satisfied(actual, bound decimal.Decimal) bool {
	compare, ok := comparisons[o]
	return ok && compare(actual, bound)
}

type PolicyType struct {
	ID          int64
	Code        string
	Description *string
	Kind        Kind
	// ParameterID is what the type's policies act on: the parameter a
	// WAIVER waives or a CHARGE adds to; nil for LIMIT.
	ParameterID *int64
	Active      bool
	CreatedAt   time.Time
	UpdatedAt   *time.Time
}

type PolicyGroup struct {
	ID         int64
	WalletType string
	Currency   string
	Tier       string
	CreatedAt  time.Time
	UpdatedAt  *time.Time
}

// PolicyKey is a policy's identity: a custom policy with the same key
// overrides the system one.
type PolicyKey struct {
	PolicyTypeID    int64
	TransactionType string
	Channel         string
	Direction       Direction
	WindowType      WindowType
	MeasureID       int64 // 0 when the policy has no measure
}

type Policy struct {
	ID              int64
	PolicyGroupID   int64
	PolicyTypeID    int64
	PolicyType      string
	Kind            Kind   // from the type
	ParameterID     *int64 // from the type: what the policy acts on
	TransactionType string
	Channel         string
	Direction       Direction
	WindowType      WindowType
	// MeasureParameterID is what a LIMIT or WAIVER measures and adds to
	// usage, or what a CHARGE's window cap counts.
	MeasureParameterID *int64
	// RangeParameterID is what picks the detail a transaction takes.
	RangeParameterID int64
	Details          []Detail // in range order
	// IsEnforced false keeps the policy out of the engine; it is still
	// returned as config.
	IsEnforced    bool
	EffectiveFrom time.Time
	EffectiveTo   *time.Time
	Source        Source
	CreatedAt     time.Time
	UpdatedAt     *time.Time
}

func (v Policy) Key() PolicyKey {
	return PolicyKey{PolicyTypeID: v.PolicyTypeID, TransactionType: v.TransactionType, Channel: v.Channel, Direction: v.Direction, WindowType: v.WindowType, MeasureID: idOf(v.MeasureParameterID)}
}

// Matches reports whether the policy's selectors cover a transaction.
func (v Policy) Matches(transactionType, channel string, direction Direction) bool {
	return (v.TransactionType == All || v.TransactionType == transactionType) &&
		(v.Channel == All || v.Channel == channel) &&
		(v.Direction == DirectionAll || v.Direction == direction)
}

type CustomPolicy struct {
	ID              int64
	WalletID        string
	PolicyTypeID    int64
	PolicyType      string
	Kind            Kind   // from the type
	ParameterID     *int64 // from the type
	TransactionType string
	Channel         string
	Direction       Direction
	WindowType      WindowType
	// MeasureParameterID and RangeParameterID: as Policy.
	MeasureParameterID *int64
	RangeParameterID   int64
	Details            []Detail // in range order
	// IsEnforced false keeps the policy out of the engine; it is still
	// returned as config.
	IsEnforced    bool
	EffectiveFrom time.Time
	EffectiveTo   *time.Time
	Reason        *string
	CreatedBy     string
	CreatedAt     time.Time
	UpdatedAt     *time.Time
}

func (v CustomPolicy) Key() PolicyKey {
	return PolicyKey{PolicyTypeID: v.PolicyTypeID, TransactionType: v.TransactionType, Channel: v.Channel, Direction: v.Direction, WindowType: v.WindowType, MeasureID: idOf(v.MeasureParameterID)}
}

type AuditAction string

const (
	AuditInsert AuditAction = "INSERT"
	AuditUpdate AuditAction = "UPDATE"
	AuditDelete AuditAction = "DELETE"
)

type AuditLog struct {
	ID        int64
	Entity    string // policy_type | policy_group | policy | custom_policy
	EntityKey string
	Action    AuditAction
	OldValue  json.RawMessage
	NewValue  json.RawMessage
	UpdatedBy string
	UpdatedAt time.Time
}

type Source string

const (
	SourceSystem Source = "SYSTEM"
	SourceCustom Source = "USER"
)

func idOf(value *int64) int64 {
	if value == nil {
		return 0
	}
	return *value
}

// Detail is one range of a policy and the numbers that apply in it. A
// transaction takes the detail whose range holds the policy's range base;
// a policy that is not tiered has one detail from 0 with no end.
type Detail struct {
	ID              int64
	RangeFrom       decimal.Decimal  // inclusive
	RangeTo         *decimal.Decimal // exclusive; nil: no end
	ValueType       ValueType        // CHARGE only
	BaseParameterID *int64           // PERCENTAGE only: what value is a percentage of
	Operator        Operator         // LIMIT only
	Value           decimal.Decimal
	Cap             *decimal.Decimal // charges only
}

// Covers reports whether the detail's range holds x.
func (d Detail) Covers(x decimal.Decimal) bool {
	return x.GreaterThanOrEqual(d.RangeFrom) && (d.RangeTo == nil || x.LessThan(*d.RangeTo))
}

// Detail returns the detail whose range holds x, if any.
func (v Policy) Detail(x decimal.Decimal) (Detail, bool) {
	for _, detail := range v.Details {
		if detail.Covers(x) {
			return detail, true
		}
	}
	return Detail{}, false
}

// Dependencies are what the parameter the policy acts on is computed from:
// its range, its measure (unless it is that parameter: a charge capped in
// what it charged) and its details' bases. A LIMIT acts on none.
func (v Policy) Dependencies() []parameter.Dependency {
	if v.ParameterID == nil {
		return nil
	}
	target := *v.ParameterID
	inputs := []int64{v.RangeParameterID}
	if v.MeasureParameterID != nil && *v.MeasureParameterID != target {
		inputs = append(inputs, *v.MeasureParameterID)
	}
	for _, detail := range v.Details {
		if detail.BaseParameterID != nil {
			inputs = append(inputs, *detail.BaseParameterID)
		}
	}
	result := make([]parameter.Dependency, len(inputs))
	for i, input := range inputs {
		result[i] = parameter.Dependency{Parameter: target, Input: input}
	}
	return result
}
