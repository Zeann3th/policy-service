// Package parameter manages the parameters catalog: the named numbers the
// engine computes for each side of a transaction (AMOUNT, FEE, NET_FEE),
// in the order their dependencies give. The engine only knows the inputs
// it fills from a transaction (Amount, Count); every other parameter, and
// how parameters combine, is data.
package parameter

import (
	"context"
	"slices"
	"time"

	"github.com/zeann3th/policy-service/internal/core"
)

// The inputs the engine fills from a transaction.
const (
	Amount = "AMOUNT" // the transaction amount
	Count  = "COUNT"  // 1: what a transaction adds to a count
)

// Source says how the engine knows a parameter's value.
type Source string

const (
	SourceInput    Source = "INPUT"    // from the transaction (Amount, Count)
	SourcePolicy   Source = "POLICY"   // the sum of the lines of the CHARGE policies adding to it
	SourceExpr     Source = "EXPR"     // its expression over other parameters
	SourceExternal Source = "EXTERNAL" // known to another service only: never computed
)

var sources = []Source{SourceInput, SourcePolicy, SourceExpr, SourceExternal}

// creatable are the sources a new parameter may have: the inputs are the
// ones the engine fills.
var creatable = []Source{SourcePolicy, SourceExpr, SourceExternal}

func (s Source) Valid() bool { return slices.Contains(sources, s) }

// Computed reports whether the engine knows the parameter's value.
func (s Source) Computed() bool { return s != SourceExternal }

type Parameter struct {
	ID          int64
	Code        string
	Description *string
	Source      Source
	Expression  *string // EXPR only
	// Reported parameters are a side's charges in a reservation response.
	Reported  bool
	Active    bool
	CreatedAt time.Time
	UpdatedAt *time.Time
}

// Dependency says that Parameter is computed from Input.
type Dependency struct {
	Parameter int64
	Input     int64
}

type Response struct {
	ID          int64      `json:"id"`
	Code        string     `example:"NET_FEE" json:"code"`
	Description *string    `json:"description,omitempty"`
	Source      Source     `enums:"INPUT,POLICY,EXPR,EXTERNAL" json:"source"`
	Expression  *string    `example:"FEE - min(FEE_DISCOUNT, FEE)" json:"expression,omitempty"`
	Reported    bool       `json:"reported"`
	Active      bool       `json:"active"`
	CreatedAt   time.Time  `format:"date-time" json:"createdAt"`
	UpdatedAt   *time.Time `format:"date-time" json:"updatedAt,omitempty"`
}

type CreateRequest struct {
	Code        string  `binding:"required" example:"NET_FEE" json:"code"`
	Description *string `json:"description"`
	// Source is fixed once created: POLICY (charges add to it), EXPR (its
	// expression) or EXTERNAL (another service's).
	Source Source `binding:"required,oneof=POLICY EXPR EXTERNAL" enums:"POLICY,EXPR,EXTERNAL" json:"source"`
	// Expression is required for EXPR and absent otherwise: + - * / ( ),
	// min and max over parameter codes and numbers.
	Expression *string `example:"FEE - min(FEE_DISCOUNT, FEE)" json:"expression"`
	// Reported lists the parameter in a side's charges; defaults to false.
	Reported  *bool  `json:"reported"`
	Active    *bool  `json:"active"`
	UpdatedBy string `binding:"required" example:"admin" json:"updatedBy"`
}

type UpdateRequest struct {
	Description *string `json:"description"`
	Expression  *string `example:"FEE - min(FEE_DISCOUNT, FEE)" json:"expression"`
	Reported    *bool   `binding:"required" json:"reported"`
	Active      *bool   `binding:"required" json:"active"`
	UpdatedBy   string  `binding:"required" example:"admin" json:"updatedBy"`
}

type Store interface {
	Create(context.Context, CreateRequest) (Parameter, error)
	Get(context.Context, int64) (Parameter, error)
	List(context.Context, int32, int32) ([]Parameter, int64, error)
	// ListAll returns the whole catalog in id order.
	ListAll(context.Context) ([]Parameter, error)
	Update(context.Context, int64, UpdateRequest) (Parameter, error)
	Delete(context.Context, int64, string) error
	// ListPolicyDependencies returns what parameters depend on through the
	// policies acting on them, leaving out the policy excludePolicyID.
	ListPolicyDependencies(ctx context.Context, excludePolicyID int64) ([]Dependency, error)
}

type Service interface {
	Create(context.Context, CreateRequest) (Response, error)
	Get(context.Context, int64) (Response, error)
	List(context.Context, core.PageRequest) (core.Page[Response], error)
	Update(context.Context, int64, UpdateRequest) (Response, error)
	Delete(context.Context, int64, core.ActorRequest) error
	// Catalog returns the active parameters, ready to evaluate.
	Catalog(context.Context) (Catalog, error)
	// CheckPolicy reports whether a policy's dependencies keep every
	// parameter computable: no cycle with the catalog and the other
	// policies. policyID is the policy being rewritten, 0 for a new one.
	CheckPolicy(ctx context.Context, policyID int64, dependencies []Dependency) error
}
