package parameter

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/shopspring/decimal"
)

// Expression is a parsed EXPR parameter: decimal arithmetic over other
// parameters, so money stays exact. Grammar:
//
//	expr   = term { ("+" | "-") term }
//	term   = factor { ("*" | "/") factor }
//	factor = number | CODE | func "(" expr { "," expr } ")" | "(" expr ")" | "-" factor
//
// CODE is a parameter code (FEE, NET_FEE); func is one of functions.
type Expression struct {
	root  node
	names []string
}

// Lookup returns a parameter's value for this transaction; false when it
// has none (an EXTERNAL or inactive parameter).
type Lookup func(code string) (decimal.Decimal, bool)

type node interface {
	eval(Lookup) (decimal.Decimal, error)
}

// functions are the calls an expression may make; each takes two or more
// arguments.
var functions = map[string]func(first decimal.Decimal, rest ...decimal.Decimal) decimal.Decimal{
	"min": decimal.Min,
	"max": decimal.Max,
}

// operators are the binary operators, by precedence level (term binds
// tighter than expr).
var (
	additive = map[rune]func(a, b decimal.Decimal) (decimal.Decimal, error){
		'+': func(a, b decimal.Decimal) (decimal.Decimal, error) { return a.Add(b), nil },
		'-': func(a, b decimal.Decimal) (decimal.Decimal, error) { return a.Sub(b), nil },
	}
	multiplicative = map[rune]func(a, b decimal.Decimal) (decimal.Decimal, error){
		'*': func(a, b decimal.Decimal) (decimal.Decimal, error) { return a.Mul(b), nil },
		'/': func(a, b decimal.Decimal) (decimal.Decimal, error) {
			if b.IsZero() {
				return decimal.Zero, errors.New("division by zero")
			}
			return a.Div(b), nil
		},
	}
)

// ErrNoValue is returned by Eval when a parameter it reads has no value.
var ErrNoValue = errors.New("a parameter it reads has no value")

// Parse parses an expression.
func Parse(text string) (*Expression, error) {
	p := &parser{text: text}
	p.next()
	root, err := p.expr()
	if err != nil {
		return nil, err
	}
	if p.token.kind != tokenEnd {
		return nil, p.errorf("unexpected %q", p.token.text)
	}
	return &Expression{root: root, names: p.names}, nil
}

// Names returns the parameter codes the expression reads, in first-use
// order.
func (e *Expression) Names() []string { return slices.Clone(e.names) }

// Eval computes the expression; ErrNoValue when a parameter it reads has
// no value.
func (e *Expression) Eval(lookup Lookup) (decimal.Decimal, error) { return e.root.eval(lookup) }

type number decimal.Decimal

func (n number) eval(Lookup) (decimal.Decimal, error) { return decimal.Decimal(n), nil }

type name string

func (n name) eval(lookup Lookup) (decimal.Decimal, error) {
	if value, ok := lookup(string(n)); ok {
		return value, nil
	}
	return decimal.Zero, fmt.Errorf("%w: %s", ErrNoValue, string(n))
}

type negate struct{ operand node }

func (n negate) eval(lookup Lookup) (decimal.Decimal, error) {
	value, err := n.operand.eval(lookup)
	return value.Neg(), err
}

type binary struct {
	apply       func(a, b decimal.Decimal) (decimal.Decimal, error)
	left, right node
}

func (b binary) eval(lookup Lookup) (decimal.Decimal, error) {
	left, err := b.left.eval(lookup)
	if err != nil {
		return decimal.Zero, err
	}
	right, err := b.right.eval(lookup)
	if err != nil {
		return decimal.Zero, err
	}
	return b.apply(left, right)
}

type call struct {
	apply func(first decimal.Decimal, rest ...decimal.Decimal) decimal.Decimal
	args  []node
}

func (c call) eval(lookup Lookup) (decimal.Decimal, error) {
	values := make([]decimal.Decimal, len(c.args))
	for i, arg := range c.args {
		value, err := arg.eval(lookup)
		if err != nil {
			return decimal.Zero, err
		}
		values[i] = value
	}
	return c.apply(values[0], values[1:]...), nil
}

type tokenKind int

const (
	tokenEnd tokenKind = iota
	tokenNumber
	tokenIdent
	tokenSymbol
)

type token struct {
	kind tokenKind
	text string
	at   int
}

type parser struct {
	text  string
	pos   int
	token token
	names []string
}

func (p *parser) errorf(format string, args ...any) error {
	return fmt.Errorf("expression at %d: %s", p.token.at+1, fmt.Sprintf(format, args...))
}

func (p *parser) next() {
	for p.pos < len(p.text) && unicode.IsSpace(rune(p.text[p.pos])) {
		p.pos++
	}
	start := p.pos
	switch {
	case p.pos >= len(p.text):
		p.token = token{kind: tokenEnd, at: start}
	case isDigit(p.text[p.pos]):
		for p.pos < len(p.text) && (isDigit(p.text[p.pos]) || p.text[p.pos] == '.') {
			p.pos++
		}
		p.token = token{kind: tokenNumber, text: p.text[start:p.pos], at: start}
	case isIdentStart(p.text[p.pos]):
		for p.pos < len(p.text) && (isIdentStart(p.text[p.pos]) || isDigit(p.text[p.pos])) {
			p.pos++
		}
		p.token = token{kind: tokenIdent, text: p.text[start:p.pos], at: start}
	default:
		p.pos++
		p.token = token{kind: tokenSymbol, text: p.text[start:p.pos], at: start}
	}
}

func (p *parser) symbol(text string) bool { return p.token.kind == tokenSymbol && p.token.text == text }

// level parses operands joined by the operators of one precedence level.
func (p *parser) level(operand func() (node, error), operators map[rune]func(a, b decimal.Decimal) (decimal.Decimal, error)) (node, error) {
	left, err := operand()
	if err != nil {
		return nil, err
	}
	for p.token.kind == tokenSymbol {
		apply, ok := operators[rune(p.token.text[0])]
		if !ok {
			break
		}
		p.next()
		right, err := operand()
		if err != nil {
			return nil, err
		}
		left = binary{apply: apply, left: left, right: right}
	}
	return left, nil
}

func (p *parser) expr() (node, error) { return p.level(p.term, additive) }

func (p *parser) term() (node, error) { return p.level(p.factor, multiplicative) }

func (p *parser) factor() (node, error) {
	current := p.token
	switch {
	case current.kind == tokenNumber:
		value, err := decimal.NewFromString(current.text)
		if err != nil {
			return nil, p.errorf("bad number %q", current.text)
		}
		p.next()
		return number(value), nil
	case p.symbol("-"):
		p.next()
		operand, err := p.factor()
		return negate{operand: operand}, err
	case p.symbol("("):
		p.next()
		inner, err := p.expr()
		if err != nil {
			return nil, err
		}
		return inner, p.expect(")")
	case current.kind == tokenIdent:
		p.next()
		if !p.symbol("(") {
			code := strings.ToUpper(current.text)
			if !slices.Contains(p.names, code) {
				p.names = append(p.names, code)
			}
			return name(code), nil
		}
		return p.call(current)
	case current.kind == tokenEnd:
		return nil, p.errorf("unexpected end")
	default:
		return nil, p.errorf("unexpected %q", current.text)
	}
}

func (p *parser) call(function token) (node, error) {
	apply, ok := functions[function.text]
	if !ok {
		return nil, p.errorf("unknown function %q", function.text)
	}
	p.next() // (
	var args []node
	for {
		arg, err := p.expr()
		if err != nil {
			return nil, err
		}
		args = append(args, arg)
		if !p.symbol(",") {
			break
		}
		p.next()
	}
	if len(args) < 2 {
		return nil, p.errorf("%s needs at least two arguments", function.text)
	}
	return call{apply: apply, args: args}, p.expect(")")
}

func (p *parser) expect(symbol string) error {
	if !p.symbol(symbol) {
		return p.errorf("expected %q", symbol)
	}
	p.next()
	return nil
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isIdentStart(c byte) bool { return c == '_' || unicode.IsLetter(rune(c)) }
