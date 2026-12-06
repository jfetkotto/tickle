package tcl

import (
	"math"
	"math/big"
	"math/rand"
	"strings"

	"github.com/jfetkotto/upfparse/internal/tcl/parse"
)

// This file is expr: a parser for the operators of Tcl(n) "Operators" and an
// evaluator. The expression text is parsed once into a tree and cached, and
// $variables, [commands] and "strings" inside it are substituted when it is
// evaluated, as Tcl does for a braced expression.

type exprKind int

const (
	eNum exprKind = iota
	eStr
	ePart // $var, [cmd], "quoted"
	eUnary
	eBinary
	eAnd
	eOr
	eCond
	eFunc
)

type exprNode struct {
	kind exprKind
	op   string
	n    num
	s    string
	part parse.Part
	args []*exprNode
}

type exprToken struct {
	kind  int // tkNum, tkStr, tkPart, tkOp, tkIdent, tkEOF
	text  string
	n     num
	part  parse.Part
	start int
}

const (
	tkEOF = iota
	tkNum
	tkStr
	tkPart
	tkOp
	tkIdent
)

type exprParser struct {
	text string
	pos  int
	tok  exprToken
}

// exprErr builds a syntax error in Tcl's format: with the position marked
// "_@_" when it is known.
func exprErr(text, msg string, pos int) error {
	if pos >= 0 {
		if pos > len(text) {
			pos = len(text)
		}
		return errorf("%s at _@_\nin expression \"%s_@_%s\"", msg, text[:pos], text[pos:])
	}
	return errorf("%s\nin expression \"%s\"", msg, text)
}

func barewordErr(text, word string) error {
	return errorf("invalid bareword %q\nin expression %q;\nshould be \"$%s\" or \"{%s}\" or \"%s(...)\" or ...", word, text, word, word, word)
}

// parseExpr turns expression text into a tree.
func parseExpr(text string) (*exprNode, error) {
	p := &exprParser{text: text}
	if err := p.next(); err != nil {
		return nil, err
	}
	if p.tok.kind == tkEOF {
		return nil, exprErr(text, "empty expression", -1)
	}
	n, err := p.parseCond()
	if err != nil {
		return nil, err
	}
	if p.tok.kind != tkEOF {
		if p.isOp(")") {
			return nil, exprErr(text, "unbalanced close paren", -1)
		}
		return nil, exprErr(text, "missing operator", p.tok.start)
	}
	return n, nil
}

var exprOps = []string{"**", "<<", ">>", "<=", ">=", "==", "!=", "&&", "||",
	"*", "/", "%", "+", "-", "<", ">", "&", "^", "|", "?", ":", "!", "~", "(", ")", ","}

func (p *exprParser) next() error {
	s := p.text
	for p.pos < len(s) && (isTclSpace(s[p.pos])) {
		p.pos++
	}
	start := p.pos
	if p.pos >= len(s) {
		p.tok = exprToken{kind: tkEOF, start: start}
		return nil
	}
	c := s[p.pos]
	switch {
	case c == '$' || c == '[' || c == '"':
		part, end, ds := parse.ParseSubst("", s, p.pos)
		if len(ds) > 0 {
			return exprErr(s, tclSyntaxMessage(ds[0].Message), -1)
		}
		if l, ok := part.(*parse.Literal); ok && l.Text == "$" {
			return exprErr(s, `invalid character "$"`, -1)
		}
		p.pos = end
		p.tok = exprToken{kind: tkPart, part: part, start: start}
		return nil
	case c == '{':
		depth, i := 1, p.pos+1
		for i < len(s) && depth > 0 {
			switch s[i] {
			case '\\':
				i++
			case '{':
				depth++
			case '}':
				depth--
			}
			i++
		}
		if depth > 0 {
			return exprErr(s, "missing close-brace", -1)
		}
		p.tok = exprToken{kind: tkStr, text: s[p.pos+1 : i-1], start: start}
		p.pos = i
		return nil
	case c >= '0' && c <= '9' || c == '.' && p.pos+1 < len(s) && s[p.pos+1] >= '0' && s[p.pos+1] <= '9':
		i := p.pos
		hex := c == '0' && i+1 < len(s) && (s[i+1] == 'x' || s[i+1] == 'X')
		for i < len(s) {
			ch := s[i]
			if ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch == '_' || ch == '.' {
				i++
			} else if (ch == '+' || ch == '-') && !hex && (s[i-1] == 'e' || s[i-1] == 'E') {
				i++
			} else {
				break
			}
		}
		n, ok := parseNumber(s[p.pos:i])
		if !ok {
			return barewordErr(s, s[p.pos:i])
		}
		p.tok = exprToken{kind: tkNum, n: n, start: start}
		p.pos = i
		return nil
	case c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z':
		i := p.pos
		for i < len(s) && (s[i] == '_' || s[i] >= 'a' && s[i] <= 'z' || s[i] >= 'A' && s[i] <= 'Z' || s[i] >= '0' && s[i] <= '9' || s[i] == ':') {
			i++
		}
		p.tok = exprToken{kind: tkIdent, text: s[p.pos:i], start: start}
		p.pos = i
		return nil
	}
	for _, op := range exprOps {
		if strings.HasPrefix(s[p.pos:], op) {
			p.tok = exprToken{kind: tkOp, text: op, start: start}
			p.pos += len(op)
			return nil
		}
	}
	return exprErr(s, "invalid character \""+string(c)+"\"", -1)
}

func (p *exprParser) isOp(op string) bool { return p.tok.kind == tkOp && p.tok.text == op }

func (p *exprParser) parseCond() (*exprNode, error) {
	c, err := p.parseBinary(0)
	if err != nil {
		return nil, err
	}
	if !p.isOp("?") {
		return c, nil
	}
	if err := p.next(); err != nil {
		return nil, err
	}
	a, err := p.parseCond()
	if err != nil {
		return nil, err
	}
	if !p.isOp(":") {
		return nil, exprErr(p.text, `missing operator ":"`, p.tok.start)
	}
	if err := p.next(); err != nil {
		return nil, err
	}
	b, err := p.parseCond()
	if err != nil {
		return nil, err
	}
	return &exprNode{kind: eCond, args: []*exprNode{c, a, b}}, nil
}

// binary operator levels, loosest first (Tcl(n) "Operators").
var binLevels = [][]string{
	{"||"}, {"&&"}, {"|"}, {"^"}, {"&"},
	{"in", "ni"}, {"eq", "ne"}, {"==", "!="},
	{"<", ">", "<=", ">="}, {"<<", ">>"}, {"+", "-"}, {"*", "/", "%"},
}

func (p *exprParser) curBinOp(level int) (string, bool) {
	for _, op := range binLevels[level] {
		if p.isOp(op) || (p.tok.kind == tkIdent && p.tok.text == op && (op == "in" || op == "ni" || op == "eq" || op == "ne")) {
			return op, true
		}
	}
	return "", false
}

func (p *exprParser) parseBinary(level int) (*exprNode, error) {
	if level >= len(binLevels) {
		return p.parsePow()
	}
	left, err := p.parseBinary(level + 1)
	if err != nil {
		return nil, err
	}
	for {
		op, ok := p.curBinOp(level)
		if !ok {
			return left, nil
		}
		if err := p.next(); err != nil {
			return nil, err
		}
		right, err := p.parseBinary(level + 1)
		if err != nil {
			return nil, err
		}
		switch op {
		case "&&":
			left = &exprNode{kind: eAnd, args: []*exprNode{left, right}}
		case "||":
			left = &exprNode{kind: eOr, args: []*exprNode{left, right}}
		default:
			left = &exprNode{kind: eBinary, op: op, args: []*exprNode{left, right}}
		}
	}
}

func (p *exprParser) parseUnary() (*exprNode, error) {
	if p.tok.kind == tkOp && (p.tok.text == "-" || p.tok.text == "+" || p.tok.text == "~" || p.tok.text == "!") {
		op := p.tok.text
		if err := p.next(); err != nil {
			return nil, err
		}
		arg, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return &exprNode{kind: eUnary, op: op, args: []*exprNode{arg}}, nil
	}
	return p.parsePrimary()
}

// parsePow handles "**": its operands are unary expressions, so -2**2 is
// (-2)**2 as in Tcl, and it is right associative.
func (p *exprParser) parsePow() (*exprNode, error) {
	base, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	if p.isOp("**") {
		if err := p.next(); err != nil {
			return nil, err
		}
		exp, err := p.parsePow()
		if err != nil {
			return nil, err
		}
		return &exprNode{kind: eBinary, op: "**", args: []*exprNode{base, exp}}, nil
	}
	return base, nil
}

func (p *exprParser) parsePrimary() (*exprNode, error) {
	t := p.tok
	switch t.kind {
	case tkEOF:
		return nil, exprErr(p.text, "missing operand", t.start)
	case tkNum:
		if err := p.next(); err != nil {
			return nil, err
		}
		return &exprNode{kind: eNum, n: t.n}, nil
	case tkStr:
		if err := p.next(); err != nil {
			return nil, err
		}
		return &exprNode{kind: eStr, s: t.text}, nil
	case tkPart:
		if err := p.next(); err != nil {
			return nil, err
		}
		return &exprNode{kind: ePart, part: t.part}, nil
	case tkOp:
		if t.text == "(" {
			if err := p.next(); err != nil {
				return nil, err
			}
			n, err := p.parseCond()
			if err != nil {
				return nil, err
			}
			if !p.isOp(")") {
				return nil, exprErr(p.text, "unbalanced open paren", -1)
			}
			if err := p.next(); err != nil {
				return nil, err
			}
			return n, nil
		}
		return nil, exprErr(p.text, "missing operand", t.start)
	case tkIdent:
		name := t.text
		// A function call: the name is followed by "(".
		if p.pos < len(p.text) && p.text[p.pos] == '(' {
			if err := p.next(); err != nil { // consumes "("
				return nil, err
			}
			if err := p.next(); err != nil {
				return nil, err
			}
			var args []*exprNode
			if !p.isOp(")") {
				for {
					a, err := p.parseCond()
					if err != nil {
						return nil, err
					}
					args = append(args, a)
					if p.isOp(",") {
						if err := p.next(); err != nil {
							return nil, err
						}
						continue
					}
					break
				}
			}
			if !p.isOp(")") {
				return nil, exprErr(p.text, "unbalanced open paren", -1)
			}
			if err := p.next(); err != nil {
				return nil, err
			}
			return &exprNode{kind: eFunc, op: name, args: args}, nil
		}
		if err := p.next(); err != nil {
			return nil, err
		}
		switch strings.ToLower(name) {
		case "true", "yes", "on":
			return &exprNode{kind: eNum, n: intNum(1)}, nil
		case "false", "no", "off":
			return &exprNode{kind: eNum, n: intNum(0)}, nil
		case "inf", "infinity":
			return &exprNode{kind: eNum, n: floatNum(math.Inf(1))}, nil
		case "nan":
			return &exprNode{kind: eNum, n: floatNum(math.NaN())}, nil
		}
		return nil, barewordErr(p.text, name)
	}
	return nil, exprErr(p.text, "missing operand", t.start)
}

// val is an expression value: a number, or a string that may still turn out
// to be one when an operator needs it.
type val struct {
	isNum bool
	n     num
	s     string
}

func (v val) String() string {
	if v.isNum {
		return v.n.String()
	}
	return v.s
}

func numVal(n num) val    { return val{isNum: true, n: n} }
func strVal(s string) val { return val{s: s} }
func boolVal(b bool) val {
	if b {
		return numVal(intNum(1))
	}
	return numVal(intNum(0))
}

// number returns v as a number, or a Tcl error naming the operator.
func (v val) number(op, side string) (num, error) {
	if v.isNum {
		return v.n, nil
	}
	if n, ok := parseNumber(v.s); ok {
		return n, nil
	}
	return num{}, errorf("cannot use non-numeric string \"%s\" as %soperand of %q", v.s, side, op)
}

func floatOperand(n num, op, side string) error {
	return errorf("cannot use floating-point value \"%s\" as %soperand of %q", n.String(), side, op)
}

func (v val) tryNumber() (num, bool) {
	if v.isNum {
		return v.n, true
	}
	return parseNumber(v.s)
}

func (v val) boolean() (bool, error) {
	if v.isNum {
		if v.n.k == kFloat {
			return v.n.f != 0, nil
		}
		return !(v.n.k == kInt && v.n.i == 0), nil
	}
	b, ok := parseBool(v.s)
	if !ok {
		return false, errorf("expected boolean value but got %q", v.s)
	}
	return b, nil
}

// Expr evaluates a Tcl expression and returns its value as a string.
func (in *Interp) Expr(text string) (string, error) {
	v, err := in.exprValue(text)
	if err != nil {
		return "", err
	}
	return v.String(), nil
}

// ExprBool evaluates text as a condition.
func (in *Interp) ExprBool(text string) (bool, error) {
	v, err := in.exprValue(text)
	if err != nil {
		return false, err
	}
	b, err := v.boolean()
	if err != nil {
		return false, errorf("expected boolean value but got %q", v.String())
	}
	return b, nil
}

func (in *Interp) exprValue(text string) (val, error) {
	n, ok := in.exprCache[text]
	if !ok {
		var err error
		n, err = parseExpr(text)
		if err != nil {
			return val{}, err
		}
		if len(in.exprCache) > 4096 {
			in.exprCache = map[string]*exprNode{}
		}
		in.exprCache[text] = n
	}
	return in.evalExpr(n)
}

func (in *Interp) evalExpr(n *exprNode) (val, error) {
	switch n.kind {
	case eNum:
		return numVal(n.n), nil
	case eStr:
		return strVal(n.s), nil
	case ePart:
		s, err := in.evalPart(n.part)
		if err != nil {
			return val{}, err
		}
		return strVal(s), nil
	case eAnd, eOr:
		a, err := in.evalExpr(n.args[0])
		if err != nil {
			return val{}, err
		}
		ab, err := a.boolean()
		if err != nil {
			return val{}, errorf("expected boolean value but got %q", a.String())
		}
		if n.kind == eAnd && !ab {
			return boolVal(false), nil
		}
		if n.kind == eOr && ab {
			return boolVal(true), nil
		}
		b, err := in.evalExpr(n.args[1])
		if err != nil {
			return val{}, err
		}
		bb, err := b.boolean()
		if err != nil {
			return val{}, errorf("expected boolean value but got %q", b.String())
		}
		return boolVal(bb), nil
	case eCond:
		c, err := in.evalExpr(n.args[0])
		if err != nil {
			return val{}, err
		}
		cb, err := c.boolean()
		if err != nil {
			return val{}, errorf("expected boolean value but got %q", c.String())
		}
		if cb {
			return in.evalExpr(n.args[1])
		}
		return in.evalExpr(n.args[2])
	case eUnary:
		a, err := in.evalExpr(n.args[0])
		if err != nil {
			return val{}, err
		}
		return unaryOp(n.op, a)
	case eBinary:
		a, err := in.evalExpr(n.args[0])
		if err != nil {
			return val{}, err
		}
		b, err := in.evalExpr(n.args[1])
		if err != nil {
			return val{}, err
		}
		return binaryOp(n.op, a, b)
	case eFunc:
		args := make([]val, len(n.args))
		for i, an := range n.args {
			v, err := in.evalExpr(an)
			if err != nil {
				return val{}, err
			}
			args[i] = v
		}
		return in.mathFunc(n.op, args)
	}
	return val{}, errorf("bad expression")
}

func unaryOp(op string, a val) (val, error) {
	if op == "!" {
		b, err := a.boolean()
		if err != nil {
			return val{}, errorf("cannot use non-numeric string %q as operand of \"!\"", a.String())
		}
		return boolVal(!b), nil
	}
	n, err := a.number(op, "")
	if err != nil {
		return val{}, err
	}
	switch op {
	case "+":
		return numVal(n), nil
	case "-":
		switch n.k {
		case kInt:
			if n.i == math.MinInt64 {
				return numVal(bigNum(new(big.Int).Neg(big.NewInt(n.i)))), nil
			}
			return numVal(intNum(-n.i)), nil
		case kBig:
			return numVal(bigNum(new(big.Int).Neg(n.b))), nil
		}
		return numVal(floatNum(-n.f)), nil
	case "~":
		if !n.isInt() {
			return val{}, floatOperand(n, "~", "")
		}
		return numVal(bigNum(new(big.Int).Not(n.big()))), nil
	}
	return val{}, errorf("bad unary operator %q", op)
}

func binaryOp(op string, a, b val) (val, error) {
	switch op {
	case "eq":
		return boolVal(a.String() == b.String()), nil
	case "ne":
		return boolVal(a.String() != b.String()), nil
	case "in", "ni":
		elems, err := SplitList(b.String())
		if err != nil {
			return val{}, err
		}
		found := false
		for _, e := range elems {
			if e == a.String() {
				found = true
				break
			}
		}
		return boolVal(found == (op == "in")), nil
	case "<", ">", "<=", ">=", "==", "!=":
		return compareOp(op, a, b), nil
	}
	x, err := a.number(op, "left ")
	if err != nil {
		return val{}, err
	}
	y, err := b.number(op, "right ")
	if err != nil {
		return val{}, err
	}
	switch op {
	case "+", "-", "*":
		return arith(op, x, y), nil
	case "/":
		return divide(x, y)
	case "%":
		return modulo(x, y)
	case "**":
		return power(x, y)
	case "<<", ">>":
		return shift(op, x, y)
	case "&", "|", "^":
		if !x.isInt() {
			return val{}, floatOperand(x, op, "left ")
		}
		if !y.isInt() {
			return val{}, floatOperand(y, op, "right ")
		}
		r := new(big.Int)
		switch op {
		case "&":
			r.And(x.big(), y.big())
		case "|":
			r.Or(x.big(), y.big())
		default:
			r.Xor(x.big(), y.big())
		}
		return numVal(bigNum(r)), nil
	}
	return val{}, errorf("bad operator %q", op)
}

// compareOp compares numerically when both sides are numbers, else as strings.
func compareOp(op string, a, b val) val {
	x, xok := a.tryNumber()
	y, yok := b.tryNumber()
	var c int
	switch {
	case xok && yok:
		if x.k == kFloat || y.k == kFloat {
			fx, fy := x.float(), y.float()
			if math.IsNaN(fx) || math.IsNaN(fy) {
				return boolVal(op == "!=")
			}
			switch {
			case fx < fy:
				c = -1
			case fx > fy:
				c = 1
			}
		} else {
			c = x.big().Cmp(y.big())
		}
	default:
		c = strings.Compare(a.String(), b.String())
	}
	switch op {
	case "<":
		return boolVal(c < 0)
	case ">":
		return boolVal(c > 0)
	case "<=":
		return boolVal(c <= 0)
	case ">=":
		return boolVal(c >= 0)
	case "==":
		return boolVal(c == 0)
	}
	return boolVal(c != 0)
}

func arith(op string, x, y num) val {
	if x.k == kFloat || y.k == kFloat {
		fx, fy := x.float(), y.float()
		switch op {
		case "+":
			return numVal(floatNum(fx + fy))
		case "-":
			return numVal(floatNum(fx - fy))
		}
		return numVal(floatNum(fx * fy))
	}
	if x.k == kInt && y.k == kInt {
		a, b := x.i, y.i
		switch op {
		case "+":
			if c := a + b; (c > a) == (b > 0) {
				return numVal(intNum(c))
			}
		case "-":
			if c := a - b; (c < a) == (b > 0) {
				return numVal(intNum(c))
			}
		case "*":
			if a == 0 || b == 0 {
				return numVal(intNum(0))
			}
			if c := a * b; c/b == a && !(a == -1 && b == math.MinInt64) && !(b == -1 && a == math.MinInt64) {
				return numVal(intNum(c))
			}
		}
	}
	r := new(big.Int)
	switch op {
	case "+":
		r.Add(x.big(), y.big())
	case "-":
		r.Sub(x.big(), y.big())
	default:
		r.Mul(x.big(), y.big())
	}
	return numVal(bigNum(r))
}

func divide(x, y num) (val, error) {
	if x.k == kFloat || y.k == kFloat {
		return numVal(floatNum(x.float() / y.float())), nil
	}
	if y.big().Sign() == 0 {
		return val{}, &Exception{Code: CodeError, Value: "divide by zero", ErrorCode: "ARITH DIVZERO {divide by zero}"}
	}
	q, r := new(big.Int).QuoRem(x.big(), y.big(), new(big.Int))
	if r.Sign() != 0 && (r.Sign() < 0) != (y.big().Sign() < 0) {
		q.Sub(q, big.NewInt(1))
	}
	return numVal(bigNum(q)), nil
}

func modulo(x, y num) (val, error) {
	if !x.isInt() {
		return val{}, floatOperand(x, "%", "left ")
	}
	if !y.isInt() {
		return val{}, floatOperand(y, "%", "right ")
	}
	if y.big().Sign() == 0 {
		return val{}, &Exception{Code: CodeError, Value: "divide by zero", ErrorCode: "ARITH DIVZERO {divide by zero}"}
	}
	_, r := new(big.Int).QuoRem(x.big(), y.big(), new(big.Int))
	if r.Sign() != 0 && (r.Sign() < 0) != (y.big().Sign() < 0) {
		r.Add(r, y.big())
	}
	return numVal(bigNum(r)), nil
}

func power(x, y num) (val, error) {
	if x.k == kFloat || y.k == kFloat {
		return numVal(floatNum(math.Pow(x.float(), y.float()))), nil
	}
	base, exp := x.big(), y.big()
	if exp.Sign() < 0 {
		switch {
		case base.Sign() == 0:
			return val{}, errorf("exponentiation of zero by negative power")
		case base.IsInt64() && base.Int64() == 1:
			return numVal(intNum(1)), nil
		case base.IsInt64() && base.Int64() == -1:
			if exp.Bit(0) == 0 {
				return numVal(intNum(1)), nil
			}
			return numVal(intNum(-1)), nil
		}
		return numVal(intNum(0)), nil
	}
	if base.IsInt64() && base.Int64() >= -1 && base.Int64() <= 1 {
		switch base.Int64() {
		case 0:
			if exp.Sign() == 0 {
				return numVal(intNum(1)), nil
			}
			return numVal(intNum(0)), nil
		case 1:
			return numVal(intNum(1)), nil
		}
		if exp.Bit(0) == 0 {
			return numVal(intNum(1)), nil
		}
		return numVal(intNum(-1)), nil
	}
	if !exp.IsInt64() || int64(base.BitLen())*exp.Int64() > 1<<24 {
		return val{}, errorf("exponent too large")
	}
	return numVal(bigNum(new(big.Int).Exp(base, exp, nil))), nil
}

func shift(op string, x, y num) (val, error) {
	if !x.isInt() {
		return val{}, floatOperand(x, op, "left ")
	}
	if !y.isInt() {
		return val{}, floatOperand(y, op, "right ")
	}
	if y.big().Sign() < 0 {
		return val{}, errorf("negative shift argument")
	}
	if !y.big().IsInt64() || y.big().Int64() > 1<<24 {
		if y.big().Sign() < 0 || op == ">>" {
			if op == ">>" && x.big().Sign() < 0 {
				return numVal(intNum(-1)), nil
			}
			return numVal(intNum(0)), nil
		}
		return val{}, errorf("integer value too large to represent")
	}
	n := y.big().Int64()
	if op == "<<" {
		return numVal(bigNum(new(big.Int).Lsh(x.big(), uint(n)))), nil
	}
	return numVal(bigNum(new(big.Int).Rsh(x.big(), uint(n)))), nil
}

type rngState struct{ r *rand.Rand }

func (in *Interp) mathFunc(name string, args []val) (val, error) {
	fn, ok := mathFuncs[name]
	if user, found := in.cmds["tcl::mathfunc::"+name]; found && user.proc != nil {
		// A procedure named tcl::mathfunc::NAME defines (or overrides) a function.
		call := []string{"tcl::mathfunc::" + name}
		for _, a := range args {
			call = append(call, a.String())
		}
		r, err := in.Call(call...)
		return strVal(r), err
	}
	if !ok {
		return val{}, errorf("invalid command name %q", "tcl::mathfunc::"+name)
	}
	if len(args) < fn.min {
		return val{}, errorf("not enough arguments for math function %q", name)
	}
	if fn.max >= 0 && len(args) > fn.max {
		return val{}, errorf("too many arguments for math function %q", name)
	}
	nums := make([]num, len(args))
	for i, a := range args {
		n, err := a.number(name, "")
		if err != nil {
			return val{}, errorf("expected floating-point number but got %q", a.String())
		}
		nums[i] = n
	}
	if fn.rand {
		if in.rng == nil {
			in.rng = &rngState{r: rand.New(rand.NewSource(1))}
		}
		if name == "srand" {
			in.rng.r = rand.New(rand.NewSource(int64(nums[0].float())))
			return numVal(floatNum(in.rng.r.Float64())), nil
		}
		return numVal(floatNum(in.rng.r.Float64())), nil
	}
	return fn.f(nums)
}

type mathFunc struct {
	min, max int
	rand     bool
	f        func([]num) (val, error)
}

func f1(f func(float64) float64) mathFunc {
	return mathFunc{1, 1, false, func(a []num) (val, error) {
		r := f(a[0].float())
		return numVal(floatNum(r)), nil
	}}
}

func f1domain(f func(float64) float64, ok func(float64) bool) mathFunc {
	return mathFunc{1, 1, false, func(a []num) (val, error) {
		x := a[0].float()
		if !ok(x) {
			return val{}, errorf("domain error: argument not in valid range")
		}
		return numVal(floatNum(f(x))), nil
	}}
}

func toInt(a []num) (val, error) {
	n := a[0]
	if n.k != kFloat {
		return numVal(n), nil
	}
	if math.IsNaN(n.f) || math.IsInf(n.f, 0) {
		return val{}, errorf("integer value too large to represent")
	}
	b, _ := new(big.Float).SetFloat64(math.Trunc(n.f)).Int(nil)
	return numVal(bigNum(b)), nil
}

var mathFuncs map[string]mathFunc

func init() {
	mathFuncs = map[string]mathFunc{
		"abs": {1, 1, false, func(a []num) (val, error) {
			n := a[0]
			switch n.k {
			case kFloat:
				return numVal(floatNum(math.Abs(n.f))), nil
			default:
				return numVal(bigNum(new(big.Int).Abs(n.big()))), nil
			}
		}},
		"acos": f1domain(math.Acos, func(x float64) bool { return x >= -1 && x <= 1 }),
		"asin": f1domain(math.Asin, func(x float64) bool { return x >= -1 && x <= 1 }),
		"atan": f1(math.Atan),
		"atan2": {2, 2, false, func(a []num) (val, error) {
			return numVal(floatNum(math.Atan2(a[0].float(), a[1].float()))), nil
		}},
		"bool": {1, 1, false, func(a []num) (val, error) {
			return boolVal(!(a[0].k == kInt && a[0].i == 0) && !(a[0].k == kFloat && a[0].f == 0)), nil
		}},
		"ceil":   f1(math.Ceil),
		"cos":    f1(math.Cos),
		"cosh":   f1(math.Cosh),
		"double": {1, 1, false, func(a []num) (val, error) { return numVal(floatNum(a[0].float())), nil }},
		"entier": {1, 1, false, func(a []num) (val, error) { return toInt(a) }},
		"exp":    f1(math.Exp),
		"floor":  f1(math.Floor),
		"fmod": {2, 2, false, func(a []num) (val, error) {
			return numVal(floatNum(math.Mod(a[0].float(), a[1].float()))), nil
		}},
		"hypot": {2, 2, false, func(a []num) (val, error) {
			return numVal(floatNum(math.Hypot(a[0].float(), a[1].float()))), nil
		}},
		"int":  {1, 1, false, func(a []num) (val, error) { return toInt(a) }},
		"wide": {1, 1, false, func(a []num) (val, error) { return toInt(a) }},
		"isqrt": {1, 1, false, func(a []num) (val, error) {
			if !a[0].isInt() {
				return val{}, errorf("argument to isqrt must be an integer")
			}
			if a[0].big().Sign() < 0 {
				return val{}, errorf("square root of negative argument")
			}
			return numVal(bigNum(new(big.Int).Sqrt(a[0].big()))), nil
		}},
		"log":   f1domain(math.Log, func(x float64) bool { return x >= 0 }),
		"log10": f1domain(math.Log10, func(x float64) bool { return x >= 0 }),
		"max":   {1, -1, false, func(a []num) (val, error) { return pick(a, 1), nil }},
		"min":   {1, -1, false, func(a []num) (val, error) { return pick(a, -1), nil }},
		"pow": {2, 2, false, func(a []num) (val, error) {
			return numVal(floatNum(math.Pow(a[0].float(), a[1].float()))), nil
		}},
		"rand": {0, 0, true, nil},
		"round": {1, 1, false, func(a []num) (val, error) {
			if a[0].k != kFloat {
				return numVal(a[0]), nil
			}
			return toInt([]num{floatNum(math.Round(a[0].f))})
		}},
		"sin":   f1(math.Sin),
		"sinh":  f1(math.Sinh),
		"sqrt":  f1domain(math.Sqrt, func(x float64) bool { return x >= 0 }),
		"srand": {1, 1, true, nil},
		"tan":   f1(math.Tan),
		"tanh":  f1(math.Tanh),
	}
}

// pick returns the largest (dir 1) or smallest (dir -1) of nums, keeping its
// own type.
func pick(a []num, dir int) val {
	best := a[0]
	for _, n := range a[1:] {
		var c int
		if n.k == kFloat || best.k == kFloat {
			switch fx, fy := n.float(), best.float(); {
			case fx < fy:
				c = -1
			case fx > fy:
				c = 1
			}
		} else {
			c = n.big().Cmp(best.big())
		}
		if c*dir > 0 {
			best = n
		}
	}
	return numVal(best)
}

// registerMathCommands exposes the built-in functions as the commands
// tcl::mathfunc::NAME, as Tcl does.
func registerMathCommands(in *Interp) {
	for name := range mathFuncs {
		name := name
		in.Register("tcl::mathfunc::"+name, func(in *Interp, c *Call) (string, error) {
			args := make([]val, len(c.Args)-1)
			for i, a := range c.Args[1:] {
				args[i] = strVal(a)
			}
			v, err := in.mathFunc(name, args)
			return v.String(), err
		})
	}
}
