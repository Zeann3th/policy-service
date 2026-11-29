package reservation

import (
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/zeann3th/policy-service/internal/core/policy"
)

type PartyRequest struct {
	WalletID   string `binding:"required" example:"wallet-123" json:"walletId"`
	WalletType string `binding:"required" example:"PERSONAL" json:"walletType"`
	Tier       string `binding:"required" example:"TIER_1" json:"tier"`
}

type ReserveRequest struct {
	RequestID       string           `binding:"required" example:"0193a7e2-5c1f-7b3a-9d2e-1f4c5b6a7d8e" json:"requestId"`
	TransactionType string           `binding:"required" example:"TRANSFER" json:"transactionType"`
	Channel         string           `example:"APP" json:"channel"`
	Currency        string           `binding:"required,iso4217" example:"VND" json:"currency"`
	Amount          *decimal.Decimal `binding:"required" example:"100000" json:"amount" swaggertype:"string"`
	Sender          PartyRequest     `binding:"required" json:"sender"`
	Receiver        PartyRequest     `binding:"required" json:"receiver"`
}

type ReserveResponse struct {
	ReservationID uuid.UUID   `json:"reservationId" swaggertype:"string"`
	RequestID     string      `json:"requestId"`
	Status        Status      `enums:"RESERVED,REJECTED" json:"status"`
	Sender        PartyResult `json:"sender"`
	Receiver      PartyResult `json:"receiver"`
	ResponseTime  time.Time   `format:"date-time" json:"responseTime"`
}

type ReleaseResponse struct {
	ReservationID uuid.UUID `json:"reservationId" swaggertype:"string"`
	RequestID     string    `json:"requestId"`
	Status        Status    `enums:"RELEASED" json:"status"`
	ResponseTime  time.Time `format:"date-time" json:"responseTime"`
}

type PartyResult struct {
	WalletID string `json:"walletId"`
	// Charges are the side's reported parameters a policy acted on, in the
	// order they are computed (FEE, DISCOUNT, TAX). What each means for what
	// the side pays (FEE + TAX - DISCOUNT) is the parameter's.
	Charges         []Charge        `json:"charges"`
	AppliedPolicies []AppliedPolicy `json:"appliedPolicies"`
}

// Violated reports whether the transaction breaks any of the side's
// policies (each says so in its Violated).
func (r PartyResult) Violated() bool {
	return slices.ContainsFunc(r.AppliedPolicies, func(applied AppliedPolicy) bool { return applied.Violated })
}

// Charge is one reported parameter's value for a side.
type Charge struct {
	Parameter string          `example:"FEE" json:"parameter"`
	Amount    decimal.Decimal `example:"1100" json:"amount" swaggertype:"string"`
}

// AppliedPolicy is a policy the transaction falls under, with the detail
// its range parameter picked (DetailID, the range and the numbers).
// Parameters are given by code.
type AppliedPolicy struct {
	PolicyID        int64             `json:"policyId"`
	DetailID        int64             `json:"detailId"`
	PolicyType      string            `json:"policyType"`
	Kind            policy.Kind       `enums:"LIMIT,WAIVER,CHARGE" json:"kind"`
	Parameter       string            `example:"FEE" json:"parameter,omitempty"`
	Measure         string            `example:"AMOUNT" json:"measure,omitempty"`
	Source          policy.Source     `enums:"SYSTEM,USER" json:"source"`
	TransactionType string            `json:"transactionType"`
	Channel         string            `json:"channel"`
	Direction       policy.Direction  `enums:"ALL,OUT,IN" json:"direction"`
	WindowType      policy.WindowType `enums:"TRANSACTION,DAILY,MONTHLY,LIFETIME" json:"windowType"`
	WindowStart     string            `example:"2026-11-23" json:"windowStart,omitempty"`
	RangeParameter  string            `example:"AMOUNT" json:"rangeParameter"`
	RangeFrom       decimal.Decimal   `example:"0" json:"rangeFrom" swaggertype:"string"`
	RangeTo         *decimal.Decimal  `json:"rangeTo,omitempty" swaggertype:"string"`
	ValueType       policy.ValueType  `enums:"FLAT,PERCENTAGE" json:"valueType,omitempty"`
	Base            string            `example:"AMOUNT" json:"base,omitempty"`
	Operator        policy.Operator   `enums:"EQ,NEQ,GT,GTE,LT,LTE" json:"operator,omitempty"`
	Value           decimal.Decimal   `json:"value" swaggertype:"string"`
	Cap             *decimal.Decimal  `json:"cap,omitempty" swaggertype:"string"`
	// Usage is the window total including this request (not stored when rejected).
	Usage *decimal.Decimal `json:"usage,omitempty" swaggertype:"string"`
	// Charge is what this charge line comes to (never negative), after
	// its window cap and before the type's own caps (a discount at most the
	// fee) are applied to the totals.
	Charge *decimal.Decimal `json:"charge,omitempty" swaggertype:"string"`
	// Waived (WAIVER only) is whether the waiver still had room for this
	// transaction; its parameter is waived only when every waiver had room.
	Waived   *bool `json:"waived,omitempty"`
	Violated bool  `json:"violated"`
}
