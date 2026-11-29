package policy

import (
	"time"

	"github.com/shopspring/decimal"
)

type PolicyTypeResponse struct {
	ID          int64      `json:"id"`
	Code        string     `json:"code"`
	Description *string    `json:"description,omitempty"`
	Kind        Kind       `enums:"LIMIT,WAIVER,CHARGE" json:"kind"`
	ParameterID *int64     `json:"parameterId,omitempty"`
	Active      bool       `json:"active"`
	CreatedAt   time.Time  `format:"date-time" json:"createdAt"`
	UpdatedAt   *time.Time `format:"date-time" json:"updatedAt,omitempty"`
}

type CreatePolicyTypeRequest struct {
	Code        string  `binding:"required" json:"code"`
	Description *string `json:"description"`
	// Kind is what the type's policies do; fixed once created.
	Kind Kind `binding:"required,oneof=LIMIT WAIVER CHARGE" enums:"LIMIT,WAIVER,CHARGE" json:"kind"`
	// ParameterID (parameters table, source POLICY) is what the policies
	// act on: the parameter a WAIVER waives or a CHARGE adds to. Required
	// for WAIVER and CHARGE, absent for LIMIT; fixed once created.
	ParameterID *int64 `json:"parameterId"`
	Active      *bool  `json:"active"`
	UpdatedBy   string `binding:"required" json:"updatedBy"`
}

type UpdatePolicyTypeRequest struct {
	Description *string `json:"description"`
	Active      *bool   `binding:"required" json:"active"`
	UpdatedBy   string  `binding:"required" json:"updatedBy"`
}

type PolicyGroupResponse struct {
	ID         int64      `json:"id"`
	WalletType string     `json:"walletType"`
	Currency   string     `json:"currency"`
	Tier       string     `json:"tier"`
	CreatedAt  time.Time  `format:"date-time" json:"createdAt"`
	UpdatedAt  *time.Time `format:"date-time" json:"updatedAt,omitempty"`
}

type CreatePolicyGroupRequest struct {
	WalletType string `binding:"required" json:"walletType"`
	Currency   string `binding:"required,iso4217" json:"currency"`
	Tier       string `binding:"required" json:"tier"`
	UpdatedBy  string `binding:"required" json:"updatedBy"`
}

type PolicyResponse struct {
	ID                 int64            `json:"id"`
	PolicyGroupID      int64            `json:"policyGroupId"`
	PolicyTypeID       int64            `json:"policyTypeId"`
	TransactionType    string           `json:"transactionType"`
	Channel            string           `json:"channel"`
	Direction          Direction        `enums:"ALL,OUT,IN" json:"direction"`
	WindowType         WindowType       `enums:"TRANSACTION,DAILY,MONTHLY,LIFETIME" json:"windowType"`
	IsEnforced         bool             `json:"isEnforced"`
	MeasureParameterID *int64           `json:"measureParameterId,omitempty"`
	RangeParameterID   int64            `json:"rangeParameterId"`
	Details            []DetailResponse `json:"details"`
	EffectiveFrom      time.Time        `format:"date-time" json:"effectiveFrom"`
	EffectiveTo        *time.Time       `format:"date-time" json:"effectiveTo,omitempty"`
	CreatedAt          time.Time        `format:"date-time" json:"createdAt"`
	UpdatedAt          *time.Time       `format:"date-time" json:"updatedAt,omitempty"`
}

// PolicyFields are what a system or custom policy is created with.
type PolicyFields struct {
	PolicyTypeID    int64      `binding:"required,gt=0" json:"policyTypeId"`
	TransactionType string     `json:"transactionType"`
	Channel         string     `json:"channel"`
	Direction       Direction  `binding:"omitempty,oneof=ALL OUT IN" enums:"ALL,OUT,IN" json:"direction"`
	WindowType      WindowType `binding:"omitempty,oneof=TRANSACTION DAILY MONTHLY LIFETIME" enums:"TRANSACTION,DAILY,MONTHLY,LIFETIME" json:"windowType"`
	// MeasureParameterID (parameters table) is what a LIMIT or WAIVER
	// measures and adds to usage (COUNT adds 1), or what a CHARGE's window
	// cap counts (COUNT, or the type's parameter: the amount charged).
	// Required for LIMIT and WAIVER, and for a CHARGE over DAILY / MONTHLY /
	// LIFETIME; absent for a CHARGE per TRANSACTION.
	MeasureParameterID *int64 `json:"measureParameterId"`
	PolicyChange
}

// PolicyChange is what an existing policy may change; its type, scope,
// window and unit are its identity and never change.
type PolicyChange struct {
	// IsEnforced false keeps the policy out of the engine: it is only
	// returned as config (e.g. balance limits for accounting). Defaults to
	// true on create and keeps the current value on update.
	IsEnforced *bool `json:"isEnforced"`
	// RangeParameterID (parameters table) is what picks the detail a
	// transaction takes; it may not depend on what the policy acts on.
	// Defaults to AMOUNT on create and keeps the current value on update.
	RangeParameterID *int64 `json:"rangeParameterId"`
	// Details are the policy's ranges and their numbers; their ranges may
	// not overlap. An update replaces them all.
	Details []DetailRequest `binding:"required,min=1,dive" json:"details"`
	// EffectiveFrom defaults to now on create and is required on update.
	EffectiveFrom *time.Time `format:"date-time" json:"effectiveFrom"`
	EffectiveTo   *time.Time `format:"date-time" json:"effectiveTo"`
}

// DetailRequest is one range of a policy: a transaction whose range base
// is in [rangeFrom, rangeTo) is priced by it alone.
type DetailRequest struct {
	// RangeFrom starts the range (inclusive); defaults to 0.
	RangeFrom decimal.Decimal `example:"0" json:"rangeFrom" swaggertype:"string"`
	// RangeTo ends the range (exclusive); absent: no end.
	RangeTo *decimal.Decimal `example:"1000000" json:"rangeTo" swaggertype:"string"`
	// ValueType says how a CHARGE reads value: FLAT, the amount, or
	// PERCENTAGE, a percentage of the base parameter. Required for CHARGE,
	// absent for LIMIT and WAIVER.
	ValueType ValueType `binding:"omitempty,oneof=FLAT PERCENTAGE" enums:"FLAT,PERCENTAGE" json:"valueType"`
	// BaseParameterID (parameters table) is what a PERCENTAGE is a
	// percentage of; absent otherwise.
	BaseParameterID *int64 `json:"baseParameterId"`
	// Operator compares a LIMIT; required for LIMIT, absent otherwise.
	Operator Operator         `binding:"omitempty,oneof=EQ NEQ GT GTE LT LTE" enums:"EQ,NEQ,GT,GTE,LT,LTE" json:"operator"`
	Value    *decimal.Decimal `binding:"required" example:"10000" json:"value" swaggertype:"string"`
	// Cap is the most a charge takes: per transaction with window
	// TRANSACTION (optional), or per window in the policy's unit (required
	// with DAILY / MONTHLY / LIFETIME). Absent for LIMIT and WAIVER.
	Cap *decimal.Decimal `example:"50000" json:"cap" swaggertype:"string"`
}

type DetailResponse struct {
	ID              int64            `json:"id"`
	RangeFrom       decimal.Decimal  `example:"0" json:"rangeFrom" swaggertype:"string"`
	RangeTo         *decimal.Decimal `json:"rangeTo,omitempty" swaggertype:"string"`
	ValueType       ValueType        `enums:"FLAT,PERCENTAGE" json:"valueType,omitempty"`
	BaseParameterID *int64           `json:"baseParameterId,omitempty"`
	Operator        Operator         `enums:"EQ,NEQ,GT,GTE,LT,LTE" json:"operator,omitempty"`
	Value           decimal.Decimal  `example:"10000" json:"value" swaggertype:"string"`
	Cap             *decimal.Decimal `json:"cap,omitempty" swaggertype:"string"`
}

type CreatePolicyRequest struct {
	PolicyFields
	UpdatedBy string `binding:"required" json:"updatedBy"`
}

type UpdatePolicyRequest struct {
	PolicyChange
	UpdatedBy string `binding:"required" json:"updatedBy"`
}

type CustomPolicyResponse struct {
	ID                 int64            `json:"id"`
	WalletID           string           `json:"walletId"`
	PolicyTypeID       int64            `json:"policyTypeId"`
	TransactionType    string           `json:"transactionType"`
	Channel            string           `json:"channel"`
	Direction          Direction        `enums:"ALL,OUT,IN" json:"direction"`
	WindowType         WindowType       `enums:"TRANSACTION,DAILY,MONTHLY,LIFETIME" json:"windowType"`
	IsEnforced         bool             `json:"isEnforced"`
	MeasureParameterID *int64           `json:"measureParameterId,omitempty"`
	RangeParameterID   int64            `json:"rangeParameterId"`
	Details            []DetailResponse `json:"details"`
	EffectiveFrom      time.Time        `format:"date-time" json:"effectiveFrom"`
	EffectiveTo        *time.Time       `format:"date-time" json:"effectiveTo,omitempty"`
	Reason             *string          `json:"reason,omitempty"`
	CreatedBy          string           `json:"createdBy"`
	CreatedAt          time.Time        `format:"date-time" json:"createdAt"`
	UpdatedAt          *time.Time       `format:"date-time" json:"updatedAt,omitempty"`
}

type CreateCustomPolicyRequest struct {
	PolicyFields
	Reason    *string `json:"reason"`
	UpdatedBy string  `binding:"required" json:"updatedBy"`
}

type UpdateCustomPolicyRequest struct {
	PolicyChange
	Reason    *string `json:"reason"`
	UpdatedBy string  `binding:"required" json:"updatedBy"`
}

type GetConfigRequest struct {
	WalletType      string `binding:"required" form:"walletType" json:"walletType"`
	Currency        string `binding:"required,iso4217" form:"currency" json:"currency"`
	Tier            string `binding:"required" form:"tier" json:"tier"`
	WalletID        string `binding:"required" form:"walletId" json:"walletId"`
	TransactionType string `form:"transactionType" json:"transactionType,omitempty"`
}

type ResolveRequest struct {
	WalletID        string
	WalletType      string
	Currency        string
	Tier            string
	TransactionType string
	Channel         string
	Direction       Direction
}

type GetConfigResponse struct {
	Rules []Rule `json:"rules"`
}

// Rule is a policy as config, with parameter codes.
type Rule struct {
	PolicyType      string       `json:"policyType"`
	Kind            Kind         `enums:"LIMIT,WAIVER,CHARGE" json:"kind"`
	Parameter       string       `example:"FEE" json:"parameter,omitempty"`
	TransactionType string       `json:"transactionType"`
	Channel         string       `json:"channel"`
	Direction       Direction    `enums:"ALL,OUT,IN" json:"direction"`
	WindowType      WindowType   `enums:"TRANSACTION,DAILY,MONTHLY,LIFETIME" json:"windowType"`
	Measure         string       `example:"AMOUNT" json:"measure,omitempty"`
	RangeParameter  string       `example:"AMOUNT" json:"rangeParameter"`
	Details         []RuleDetail `json:"details"`
	Source          Source       `enums:"SYSTEM,USER" json:"source"`
}

type RuleDetail struct {
	RangeFrom decimal.Decimal  `example:"0" json:"rangeFrom" swaggertype:"string"`
	RangeTo   *decimal.Decimal `json:"rangeTo,omitempty" swaggertype:"string"`
	ValueType ValueType        `enums:"FLAT,PERCENTAGE" json:"valueType,omitempty"`
	Base      string           `example:"AMOUNT" json:"base,omitempty"`
	Operator  Operator         `enums:"EQ,NEQ,GT,GTE,LT,LTE" json:"operator,omitempty"`
	Value     decimal.Decimal  `example:"10000" json:"value" swaggertype:"string"`
	Cap       *decimal.Decimal `json:"cap,omitempty" swaggertype:"string"`
}
