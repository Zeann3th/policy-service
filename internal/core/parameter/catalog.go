package parameter

import (
	"fmt"
	"slices"
)

// Catalog is the active parameters, with their expressions parsed.
type Catalog struct {
	ordered     []Parameter // in id order
	byID        map[int64]int
	byCode      map[string]int
	expressions map[int64]*Expression
}

// NewCatalog indexes parameters and parses their expressions; an EXPR
// reading a code not in values is an error.
func NewCatalog(values []Parameter) (Catalog, error) {
	c := Catalog{
		ordered:     slices.Clone(values),
		byID:        make(map[int64]int, len(values)),
		byCode:      make(map[string]int, len(values)),
		expressions: map[int64]*Expression{},
	}
	slices.SortFunc(c.ordered, func(a, b Parameter) int { return int(a.ID - b.ID) })
	for i, value := range c.ordered {
		c.byID[value.ID], c.byCode[value.Code] = i, i
	}
	for _, value := range c.ordered {
		if value.Source != SourceExpr {
			continue
		}
		expression, err := c.parse(value)
		if err != nil {
			return Catalog{}, err
		}
		c.expressions[value.ID] = expression
	}
	return c, nil
}

// parse parses an EXPR parameter's expression and checks the codes it
// reads are in the catalog.
func (c Catalog) parse(value Parameter) (*Expression, error) {
	if value.Expression == nil {
		return nil, fmt.Errorf("parameter %s: EXPR needs an expression", value.Code)
	}
	expression, err := Parse(*value.Expression)
	if err != nil {
		return nil, fmt.Errorf("parameter %s: %w", value.Code, err)
	}
	for _, code := range expression.Names() {
		input, ok := c.ByCode(code)
		if !ok {
			return nil, fmt.Errorf("parameter %s: %s is not an active parameter", value.Code, code)
		}
		if !input.Source.Computed() {
			return nil, fmt.Errorf("parameter %s: %s is %s, never computed here", value.Code, code, input.Source)
		}
	}
	return expression, nil
}

// All returns the parameters in id order.
func (c Catalog) All() []Parameter { return slices.Clone(c.ordered) }

func (c Catalog) Get(id int64) (Parameter, bool) {
	i, ok := c.byID[id]
	if !ok {
		return Parameter{}, false
	}
	return c.ordered[i], true
}

func (c Catalog) ByCode(code string) (Parameter, bool) {
	i, ok := c.byCode[code]
	if !ok {
		return Parameter{}, false
	}
	return c.ordered[i], true
}

// Code is a parameter's code, "" when it is not in the catalog.
func (c Catalog) Code(id *int64) string {
	if id == nil {
		return ""
	}
	value, _ := c.Get(*id)
	return value.Code
}

// Expression returns an EXPR parameter's parsed expression.
func (c Catalog) Expression(id int64) (*Expression, bool) {
	value, ok := c.expressions[id]
	return value, ok
}

// Dependencies returns what each EXPR parameter reads.
func (c Catalog) Dependencies() []Dependency {
	var result []Dependency
	for _, value := range c.ordered {
		if expression, ok := c.expressions[value.ID]; ok {
			for _, code := range expression.Names() {
				input, _ := c.ByCode(code)
				result = append(result, Dependency{Parameter: value.ID, Input: input.ID})
			}
		}
	}
	return result
}

// Order returns the catalog's parameters so that each comes after every
// parameter it depends on, through its expression and the given
// dependencies; otherwise in id order. A cycle is an error naming the
// parameters on it.
func (c Catalog) Order(dependencies []Dependency) ([]Parameter, error) {
	inputs := make(map[int64][]int64, len(c.ordered))
	waiting := make(map[int64]int, len(c.ordered))
	for _, d := range append(c.Dependencies(), dependencies...) {
		_, known := c.byID[d.Input]
		_, ownKnown := c.byID[d.Parameter]
		if !known || !ownKnown || slices.Contains(inputs[d.Input], d.Parameter) {
			continue // a parameter outside the catalog is never computed
		}
		inputs[d.Input] = append(inputs[d.Input], d.Parameter)
		waiting[d.Parameter]++
	}
	// Kahn's algorithm, taking the lowest ready id first
	result := make([]Parameter, 0, len(c.ordered))
	done := make(map[int64]bool, len(c.ordered))
	for len(result) < len(c.ordered) {
		next := -1
		for i, value := range c.ordered {
			if !done[value.ID] && waiting[value.ID] == 0 {
				next = i
				break
			}
		}
		if next < 0 {
			return nil, fmt.Errorf("parameters depend on each other: %v", c.cycle(done))
		}
		value := c.ordered[next]
		done[value.ID] = true
		result = append(result, value)
		for _, dependent := range inputs[value.ID] {
			waiting[dependent]--
		}
	}
	return result, nil
}

// cycle names the parameters left when ordering stops.
func (c Catalog) cycle(done map[int64]bool) []string {
	var codes []string
	for _, value := range c.ordered {
		if !done[value.ID] {
			codes = append(codes, value.Code)
		}
	}
	return codes
}
