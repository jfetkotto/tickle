package tcl

import (
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/jfetkotto/upfparse/diag"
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
	file string
	at   exprBase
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
	return parseExprAt(text, "", exprBase{})
}

// exprBase is where expression text starts in a file, so commands inside it
// have source positions. The zero value means no position is known.
type exprBase struct {
	known      bool
	line, char int
	conts      string
}

func parseExprAt(text, file string, at exprBase) (*exprNode, error) {
	p := &exprParser{text: text, file: file, at: at}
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
		if p.tok.kind == tkIdent {
			return nil, barewordErr(text, p.tok.text)
		}
		return nil, exprErr(text, "missing operator", p.tok.start)
	}
	return n, nil
}

var exprOps = []string{"**", "<<", ">>", "<=", ">=", "==", "!=", "&&", "||",
	"*", "/", "%", "+", "-", "<", ">", "&", "^", "|", "?", ":", "!", "~", "(", ")", ","}

func (p *exprParser) next() error {
	s := p.text
	for p.pos < len(s) {
		if isTclSpace(s[p.pos]) {
			p.pos++
		} else if s[p.pos] == '#' {
			// A comment runs to the end of the line and acts as white space.
			for p.pos < len(s) && s[p.pos] != '\n' {
				p.pos++
			}
		} else {
			break
		}
	}
	start := p.pos
	if p.pos >= len(s) {
		p.tok = exprToken{kind: tkEOF, start: start}
		return nil
	}
	c := s[p.pos]
	switch {
	case c == '$' || c == '[' || c == '"':
		var part parse.Part
		var end int
		var ds []diag.Diagnostic
		if p.at.known {
			part, end, ds = parse.ParseSubstAt(p.file, s, p.pos, p.at.line, p.at.char, p.at.contList())
		} else {
			part, end, ds = parse.ParseSubst("", s, p.pos)
		}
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
		// The number is the longest prefix of the run that reads as one.
		end := -1
		for j := i; j > p.pos; j-- {
			if _, ok := parseNumber(s[p.pos:j]); ok {
				end = j
				break
			}
		}
		isWord := func(b byte) bool {
			return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
		}
		bare := func() error {
			k := p.pos
			for k < len(s) && isWord(s[k]) {
				k++
			}
			w := s[p.pos:k]
			err := barewordErr(s, w)
			if len(w) > 2 && w[0] == '0' && strings.IndexByte("bBoO", w[1]) >= 0 && strings.Trim(w[2:], "0123456789") == "" {
				kind, code := "binary", "BINARY"
				if w[1] == 'o' || w[1] == 'O' {
					kind, code = "octal", "OCTAL"
				}
				ex := err.(*Exception)
				ex.Value += " (invalid " + kind + " number?)"
				ex.ErrorCode = "TCL PARSE EXPR BADNUMBER " + code
			}
			return err
		}
		if end < 0 {
			return bare()
		}
		if end < len(s) && isWord(s[end]) && !strings.Contains(s[p.pos:end], ".") {
			// A whole number directly followed by word characters is a
			// bareword, unless those start one of the word operators.
			rest := s[end:]
			isOp := false
			for _, op := range []string{"eq", "ne", "in", "ni", "lt", "le", "gt", "ge"} {
				if strings.HasPrefix(rest, op) && (len(rest) == 2 || !(rest[2] >= 'a' && rest[2] <= 'z' || rest[2] >= 'A' && rest[2] <= 'Z')) {
					isOp = true
				}
			}
			if !isOp {
				return bare()
			}
		}
		n, _ := parseNumber(s[p.pos:end])
		p.tok = exprToken{kind: tkNum, n: n, start: start, text: s[p.pos:end]}
		p.pos = end
		return nil
	case c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z':
		i := p.pos
		for i < len(s) && (s[i] == '_' || s[i] >= 'a' && s[i] <= 'z' || s[i] >= 'A' && s[i] <= 'Z' || s[i] >= '0' && s[i] <= '9' || s[i] == ':') {
			i++
		}
		word := s[p.pos:i]
		for _, op := range [...]string{"eq", "ne", "in", "ni", "lt", "le", "gt", "ge"} {
			if strings.HasPrefix(word, op) && (len(word) == 2 || !(word[2] >= 'a' && word[2] <= 'z' || word[2] >= 'A' && word[2] <= 'Z')) {
				i = p.pos + 2
				word = op
				break
			}
		}
		p.tok = exprToken{kind: tkIdent, text: word, start: start}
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
	{"<", ">", "<=", ">=", "lt", "gt", "le", "ge"}, {"<<", ">>"}, {"+", "-"}, {"*", "/", "%"},
}

func (p *exprParser) curBinOp(level int) (string, bool) {
	for _, op := range binLevels[level] {
		if p.isOp(op) || (p.tok.kind == tkIdent && p.tok.text == op && (op == "in" || op == "ni" || op == "eq" || op == "ne" || op == "lt" || op == "le" || op == "gt" || op == "ge")) {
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
		return &exprNode{kind: eNum, n: t.n, s: t.text}, nil
	case tkStr:
		if err := p.next(); err != nil {
			return nil, err
		}
		if n, ok := parseNumber(t.text); ok {
			return &exprNode{kind: eNum, n: n, s: t.text}, nil
		}
		return &exprNode{kind: eStr, s: t.text}, nil
	case tkPart:
		if err := p.next(); err != nil {
			return nil, err
		}
		if q, ok := t.part.(*parse.QuotedString); ok && len(q.Parts) <= 1 {
			text := ""
			lit := true
			for _, x := range q.Parts {
				if l, ok := x.(*parse.Literal); ok {
					text += l.Text
				} else {
					lit = false
				}
			}
			if n, ok := parseNumber(text); lit && ok {
				return &exprNode{kind: eNum, n: n, s: text}, nil
			}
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
		switch name {
		case "eq", "ne", "in", "ni", "lt", "le", "gt", "ge":
			return nil, exprErr(p.text, "missing operand", t.start)
		}
		// A function call: the name is followed by "(".
		fp := p.pos
		for fp < len(p.text) {
			if isTclSpace(p.text[fp]) {
				fp++
			} else if p.text[fp] == '#' {
				for fp < len(p.text) && p.text[fp] != '\n' {
					fp++
				}
			} else {
				break
			}
		}
		if fp < len(p.text) && p.text[fp] == '(' {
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
		if _, ok := parseBool(name); ok && !isNumberWord(name) {
			return &exprNode{kind: eStr, s: name}, nil
		}
		switch strings.ToLower(name) {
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

// rep is the text a string operator such as eq sees: a literal keeps the
// spelling it was written with.
func (v val) rep() string {
	if v.isNum && v.s != "" {
		return v.s
	}
	return v.String()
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
	return num{}, notNumber(v.s, op, side)
}

// notNumber is the error for a value that an operator cannot use as a number.
// A string that is a list of several elements is called a list, as in Tcl.
func notNumber(s, op, side string) error {
	if l, err := SplitList(s); err == nil && len(l) > 1 {
		e := errorf("cannot use a list as %soperand of %q", side, op)
		e.ErrorCode = "ARITH DOMAIN list"
		return e
	}
	e := errorf("cannot use non-numeric string \"%s\" as %soperand of %q", s, side, op)
	e.ErrorCode = "ARITH DOMAIN {non-numeric string}"
	return e
}

func floatOperand(n num, op, side string) error {
	e := errorf("cannot use floating-point value \"%s\" as %soperand of %q", n.String(), side, op)
	e.ErrorCode = "ARITH DOMAIN {floating-point value}"
	return e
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
		return false, badBool(v.s)
	}
	return b, nil
}

// Expr evaluates a Tcl expression and returns its value as a string.
func (in *Interp) Expr(text string) (string, error) {
	return in.exprAt(text, exprBase{})
}

// exprAt is Expr for text found at a known place in a script.
func (in *Interp) exprAt(text string, at exprBase) (string, error) {
	v, err := in.exprValueAt(text, at)
	if err != nil {
		return "", err
	}
	if !v.isNum {
		// A string that reads as a number is handed back in canonical form.
		if n, ok := parseNumber(v.s); ok {
			v = numVal(n)
		}
	}
	if v.isNum && v.n.k == kFloat && math.IsNaN(v.n.f) {
		return "", domainErr()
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
		return false, badBool(v.String())
	}
	return b, nil
}

func (at exprBase) contList() []int {
	var out []int
	for _, f := range strings.Fields(at.conts) {
		n, _ := strconv.Atoi(f)
		out = append(out, n)
	}
	return out
}

// exprBaseOf is the position of a braced expression word, if it has one.
func (in *Interp) exprBaseOf(w *parse.Word) exprBase {
	if w == nil || w.Kind != parse.Braced {
		return exprBase{}
	}
	var sb strings.Builder
	for _, c := range w.Conts {
		sb.WriteString(strconv.Itoa(c) + " ")
	}
	return exprBase{known: true, line: w.InnerPos.Line, char: w.InnerPos.Character, conts: sb.String()}
}

type exprKey struct {
	text string
	at   exprBase
}

func (in *Interp) exprValue(text string) (val, error) {
	return in.exprValueAt(text, exprBase{})
}

func (in *Interp) exprValueAt(text string, at exprBase) (val, error) {
	key := exprKey{text, at}
	n, ok := in.exprCache[key]
	if !ok {
		var err error
		n, err = parseExprAt(text, in.file, at)
		if err != nil {
			return val{}, err
		}
		if len(in.exprCache) > 4096 {
			in.exprCache = map[exprKey]*exprNode{}
		}
		in.exprCache[key] = n
	}
	return in.evalExpr(n)
}

// ExprBoolWord evaluates the condition in argument i of c, using the word's
// source position for the commands inside it.
func (in *Interp) exprBoolWord(c *Call, i int) (bool, error) {
	v, err := in.exprValueAt(c.Args[i], in.exprBaseOf(c.Word(i)))
	if err != nil {
		return false, err
	}
	b, err := v.boolean()
	if err != nil {
		return false, badBool(v.String())
	}
	return b, nil
}

func (in *Interp) evalExpr(n *exprNode) (val, error) {
	switch n.kind {
	case eNum:
		v := numVal(n.n)
		v.s = n.s
		return v, nil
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
			return val{}, badBool(a.String())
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
			return val{}, badBool(b.String())
		}
		return boolVal(bb), nil
	case eCond:
		c, err := in.evalExpr(n.args[0])
		if err != nil {
			return val{}, err
		}
		cb, err := c.boolean()
		if err != nil {
			return val{}, badBool(c.String())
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
	if op == "!" || op == "~" {
		if n, ok := a.tryNumber(); ok && n.k == kFloat && math.IsNaN(n.f) {
			text := "NaN"
			if !a.isNum {
				text = a.s
			}
			ex := errorf("cannot use non-numeric floating-point value \"%s\" as operand of %q", text, op)
			ex.ErrorCode = "ARITH DOMAIN {non-numeric floating-point value}"
			return val{}, ex
		}
	}
	if op == "!" {
		b, err := a.boolean()
		if err != nil {
			return val{}, notNumber(a.String(), "!", "")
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
		return boolVal(a.rep() == b.rep()), nil
	case "ne":
		return boolVal(a.rep() != b.rep()), nil
	case "in", "ni":
		elems, err := SplitList(b.String())
		if err != nil {
			return val{}, err
		}
		found := false
		for _, e := range elems {
			if e == a.rep() {
				found = true
				break
			}
		}
		return boolVal(found == (op == "in")), nil
	case "<", ">", "<=", ">=", "==", "!=":
		return compareOp(op, a, b), nil
	case "lt", "gt", "le", "ge":
		c := strings.Compare(a.rep(), b.rep())
		switch op {
		case "lt":
			return boolVal(c < 0), nil
		case "gt":
			return boolVal(c > 0), nil
		case "le":
			return boolVal(c <= 0), nil
		}
		return boolVal(c >= 0), nil
	}
	x, err := a.number(op, "left ")
	if err != nil {
		return val{}, err
	}
	y, err := b.number(op, "right ")
	if err != nil {
		return val{}, err
	}
	for _, o := range [...]struct {
		n    num
		side string
		v    val
	}{{x, "left ", a}, {y, "right ", b}} {
		if o.n.k == kFloat && math.IsNaN(o.n.f) {
			text := "NaN"
			if !o.v.isNum {
				text = o.v.s
			}
			ex := errorf("cannot use non-numeric floating-point value \"%s\" as %soperand of %q", text, o.side, op)
			ex.ErrorCode = "ARITH DOMAIN {non-numeric floating-point value}"
			return val{}, ex
		}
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
		c = strings.Compare(a.rep(), b.rep())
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

func zeroPowerErr() error {
	e := errorf("exponentiation of zero by negative power")
	e.ErrorCode = "ARITH DOMAIN {exponentiation of zero by negative power}"
	return e
}

func power(x, y num) (val, error) {
	if x.k == kFloat || y.k == kFloat {
		if x.float() == 0 && y.float() < 0 {
			return val{}, zeroPowerErr()
		}
		xf, yf := x.float(), y.float()
		if xf > 0 && !math.IsInf(xf, 0) && !math.IsInf(yf, 0) {
			// Go's Pow is not correctly rounded close to 1.
			if t := yf * math.Log(xf); math.Abs(t) < 1e-8 {
				return numVal(floatNum(1 + math.Expm1(t))), nil
			}
		}
		return numVal(floatNum(math.Pow(xf, yf))), nil
	}
	base, exp := x.big(), y.big()
	if exp.Sign() < 0 {
		switch {
		case base.Sign() == 0:
			return val{}, zeroPowerErr()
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

// rngState is Tcl's own generator (Park and Miller), so a seeded sequence is
// the one a real tclsh gives.
type rngState struct{ seed int64 }

func (r *rngState) next() float64 {
	const ia, im, iq, ir = 16807, 2147483647, 127773, 2836
	t := r.seed / iq
	r.seed = ia*(r.seed-t*iq) - ir*t
	if r.seed < 0 {
		r.seed += im
	}
	return float64(r.seed) * (1.0 / im)
}

func (in *Interp) mathFunc(name string, args []val) (val, error) {
	fn, ok := mathFuncs[name]
	key := in.cur.ns.prefix() + "tcl::mathfunc::" + name
	user, found := in.cmds[key]
	if !found || user.proc == nil {
		key = "tcl::mathfunc::" + name
		user, found = in.cmds[key]
	}
	if found && user.proc != nil {
		// A procedure named tcl::mathfunc::NAME defines (or overrides) a function.
		call := []string{"::" + key}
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
	if fn.rand && name == "srand" {
		n, ok := args[0].tryNumber()
		if !ok || !n.isInt() {
			e := errorf("")
			return val{}, e
		}
		seed := new(big.Int).And(n.big(), big.NewInt(0x7fffffff)).Int64()
		if seed == 0 || seed == 0x7fffffff {
			seed ^= 123459876
		}
		in.rng = &rngState{seed: seed}
		return numVal(floatNum(in.rng.next())), nil
	}
	if name == "bool" {
		b, err := args[0].boolean()
		if err != nil {
			if l, lerr := SplitList(args[0].String()); lerr == nil && len(l) > 1 {
				ex := errorf("expected boolean value but got a list")
				ex.ErrorCode = "TCL VALUE NUMBER"
				return val{}, ex
			}
			ex := badBool(args[0].String())
			ex.ErrorCode = "TCL VALUE NUMBER"
			return val{}, ex
		}
		return boolVal(b), nil
	}
	if name == "abs" && !args[0].isNum {
		// abs of a non-negative value gives it back unchanged, spelling included.
		if n, ok := parseNumber(args[0].s); ok && !strings.HasPrefix(strings.TrimLeft(args[0].s, " \t\n\r\v\f"), "-") && !(n.k == kFloat && math.IsNaN(n.f)) {
			return strVal(args[0].s), nil
		}
	}
	kind := "number"
	if floatArgFuncs[name] {
		kind = "floating-point number"
	}
	if name == "sqrt" {
		// A huge integer has a square root that fits a double even when the
		// integer itself does not.
		if n, ok := args[0].tryNumber(); ok && n.k == kBig && n.b.Sign() > 0 {
			x := new(big.Float).SetPrec(200).SetInt(n.b)
			f, _ := new(big.Float).SetPrec(200).Sqrt(x).Float64()
			return numVal(floatNum(f)), nil
		}
	}
	nums := make([]num, len(args))
	for i, a := range args {
		n, err := a.number(name, "")
		if err != nil {
			what := `"` + a.String() + `"`
			if l, lerr := SplitList(a.String()); lerr == nil && len(l) > 1 {
				what = "a list"
			}
			ex := errorf("expected %s but got %s", kind, what)
			ex.ErrorCode = "TCL VALUE NUMBER"
			return val{}, ex
		}
		nums[i] = n
	}
	if fn.rand {
		if in.rng == nil {
			in.rng = &rngState{seed: 20240229}
		}
		return numVal(floatNum(in.rng.next())), nil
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
			return val{}, domainErr()
		}
		return numVal(floatNum(f(x))), nil
	}}
}

func domainErr() error {
	e := errorf("domain error: argument not in valid range")
	e.ErrorCode = "ARITH DOMAIN {domain error: argument not in valid range}"
	return e
}

// toWide truncates to 64 bits, as wide() does.
func toWide(a []num) (val, error) {
	v, err := toInt(a)
	if err != nil {
		return v, err
	}
	n := v.n
	if n.k != kBig {
		return v, nil
	}
	m := new(big.Int).Lsh(big.NewInt(1), 64)
	u := new(big.Int).Mod(n.b, m).Uint64()
	return numVal(intNum(int64(u))), nil
}

func toInt(a []num) (val, error) {
	n := a[0]
	if n.k != kFloat {
		return numVal(n), nil
	}
	if math.IsNaN(n.f) {
		ex := errorf("floating point value is Not a Number")
		ex.ErrorCode = "TCL VALUE DOUBLE NAN"
		return val{}, ex
	}
	if math.IsInf(n.f, 0) {
		ex := errorf("integer value too large to represent")
		ex.ErrorCode = "ARITH IOVERFLOW {integer value too large to represent}"
		return val{}, ex
	}
	b, _ := new(big.Float).SetFloat64(math.Trunc(n.f)).Int(nil)
	return numVal(bigNum(b)), nil
}

// floatArgFuncs take doubles, and say so in their errors.
var floatArgFuncs = map[string]bool{
	"double": true, "ceil": true, "floor": true, "sqrt": true, "sin": true, "cos": true, "tan": true,
	"asin": true, "acos": true, "atan": true, "sinh": true, "cosh": true, "tanh": true, "exp": true,
	"log": true, "log10": true, "hypot": true, "atan2": true, "pow": true, "fmod": true,
	"acosh": true, "asinh": true, "atanh": true, "cbrt": true, "erf": true, "erfc": true, "exp2": true, "expm1": true,
	"log1p": true, "log2": true, "logb": true, "trunc": true, "gamma": true, "lgamma": true, "signbit": true,
	"copysign": true, "dim": true, "nextafter": true, "remainder": true, "fma": true,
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
		"acosh":  f1domain(math.Acosh, func(x float64) bool { return x >= 1 || math.IsNaN(x) }),
		"asinh":  f1(math.Asinh),
		"atanh":  f1domain(math.Atanh, func(x float64) bool { return (x >= -1 && x <= 1) || math.IsNaN(x) }),
		"cbrt":   f1(math.Cbrt),
		"erf":    f1(math.Erf),
		"erfc":   f1(math.Erfc),
		"exp2":   f1(math.Exp2),
		"expm1":  f1(math.Expm1),
		"log1p":  f1domain(math.Log1p, func(x float64) bool { return x >= -1 || math.IsNaN(x) }),
		"log2":   f1domain(math.Log2, func(x float64) bool { return x >= 0 || math.IsNaN(x) }),
		"logb":   f1(math.Logb),
		"trunc":  f1(math.Trunc),
		"gamma":  f1(math.Gamma),
		"lgamma": f1(func(x float64) float64 { v, _ := math.Lgamma(x); return v }),
		"signbit": {1, 1, false, func(a []num) (val, error) {
			return numVal(intNum(map[bool]int64{true: 1, false: 0}[math.Signbit(a[0].float())])), nil
		}},
		"copysign": {2, 2, false, func(a []num) (val, error) {
			return numVal(floatNum(math.Copysign(a[0].float(), a[1].float()))), nil
		}},
		"dim": {2, 2, false, func(a []num) (val, error) {
			return numVal(floatNum(math.Dim(a[0].float(), a[1].float()))), nil
		}},
		"nextafter": {2, 2, false, func(a []num) (val, error) {
			return numVal(floatNum(math.Nextafter(a[0].float(), a[1].float()))), nil
		}},
		"remainder": {2, 2, false, func(a []num) (val, error) {
			return numVal(floatNum(math.Remainder(a[0].float(), a[1].float()))), nil
		}},
		"fma": {3, 3, false, func(a []num) (val, error) {
			return numVal(floatNum(math.FMA(a[0].float(), a[1].float(), a[2].float()))), nil
		}},
		"ldexp": {2, 2, false, func(a []num) (val, error) {
			if !a[1].isInt() || !a[1].big().IsInt64() {
				return val{}, expectedInt(a[1].String())
			}
			e := a[1].big().Int64()
			if e > 5000 {
				e = 5000
			} else if e < -5000 {
				e = -5000
			}
			return numVal(floatNum(math.Ldexp(a[0].float(), int(e)))), nil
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
		"wide": {1, 1, false, toWide},
		"isqrt": {1, 1, false, func(a []num) (val, error) {
			n := a[0]
			if n.k == kFloat {
				if math.IsNaN(n.f) {
					ex := errorf("floating point value is Not a Number")
					ex.ErrorCode = "TCL VALUE DOUBLE NAN"
					return val{}, ex
				}
				v, err := toInt([]num{n})
				if err != nil {
					return val{}, err
				}
				n = v.n
			}
			if n.big().Sign() < 0 {
				ex := errorf("square root of negative argument")
				ex.ErrorCode = "ARITH DOMAIN {domain error: argument not in valid range}"
				return val{}, ex
			}
			return numVal(bigNum(new(big.Int).Sqrt(n.big()))), nil
		}},
		"log":   f1domain(math.Log, func(x float64) bool { return x >= 0 }),
		"log10": f1domain(math.Log10, func(x float64) bool { return x >= 0 }),
		"max":   {1, -1, false, func(a []num) (val, error) { return pick(a, 1), nil }},
		"min":   {1, -1, false, func(a []num) (val, error) { return pick(a, -1), nil }},
		"pow": {2, 2, false, func(a []num) (val, error) {
			return numVal(floatNum(math.Pow(a[0].float(), a[1].float()))), nil
		}},
		"isfinite": {1, 1, false, func(a []num) (val, error) {
			f := a[0].float()
			return boolVal(!math.IsInf(f, 0) && !math.IsNaN(f)), nil
		}},
		"isinf": {1, 1, false, func(a []num) (val, error) { return boolVal(math.IsInf(a[0].float(), 0)), nil }},
		"isnan": {1, 1, false, func(a []num) (val, error) { return boolVal(math.IsNaN(a[0].float())), nil }},
		"isnormal": {1, 1, false, func(a []num) (val, error) {
			f := math.Abs(a[0].float())
			return boolVal(f >= 2.2250738585072014e-308 && !math.IsInf(f, 0) && !math.IsNaN(f)), nil
		}},
		"issubnormal": {1, 1, false, func(a []num) (val, error) {
			f := math.Abs(a[0].float())
			return boolVal(f != 0 && f < 2.2250738585072014e-308), nil
		}},
		"isunordered": {2, 2, false, func(a []num) (val, error) {
			return boolVal(math.IsNaN(a[0].float()) || math.IsNaN(a[1].float())), nil
		}},
		"rand": {0, 0, true, nil},
		"round": {1, 1, false, func(a []num) (val, error) {
			if a[0].k != kFloat {
				return numVal(a[0]), nil
			}
			if math.IsNaN(a[0].f) {
				return toInt(a)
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
	registerMathOps(in)
	if ns := in.globalNS.walk([]string{"tcl", "mathop"}, true); ns != nil {
		ns.exports = []string{"*"}
	}
	if ns := in.globalNS.walk([]string{"tcl", "mathfunc"}, true); ns != nil {
		ns.exports = []string{"*"}
	}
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

// registerMathOps defines the tcl::mathop commands, which apply an expr
// operator to their arguments.
func registerMathOps(in *Interp) {
	usage := func(name, u string) error { return wrongArgs(name + " " + u) }
	fold := func(op string, ident int64) CmdFunc {
		return func(in *Interp, c *Call) (string, error) {
			a := c.Args[1:]
			switch len(a) {
			case 0:
				return intNum(ident).String(), nil
			case 1:
				v, err := unaryOp("+", strVal(a[0]))
				return v.String(), err
			}
			acc := strVal(a[0])
			for _, x := range a[1:] {
				var v val
				var err error
				if len(a) > 2 && (op == "&" || op == "|" || op == "^") && literalCmdWord(c) {
					v, err = binaryOp(op, strVal(x), acc)
				} else {
					v, err = binaryOp(op, acc, strVal(x))
				}
				if err != nil {
					return "", err
				}
				acc = v
			}
			return acc.String(), nil
		}
	}
	for op, id := range map[string]int64{"+": 0, "*": 1, "&": -1, "|": 0, "^": 0} {
		in.Register("tcl::mathop::"+op, fold(op, id))
	}
	in.Register("tcl::mathop::**", func(in *Interp, c *Call) (string, error) {
		a := c.Args[1:]
		switch len(a) {
		case 0:
			return "1", nil
		case 1:
			v, err := unaryOp("+", strVal(a[0]))
			return v.String(), err
		}
		acc := strVal(a[len(a)-1])
		for i := len(a) - 2; i >= 0; i-- {
			v, err := binaryOp("**", strVal(a[i]), acc)
			if err != nil {
				return "", err
			}
			acc = v
		}
		return acc.String(), nil
	})
	for _, op := range []string{"-", "/"} {
		op := op
		in.Register("tcl::mathop::"+op, func(in *Interp, c *Call) (string, error) {
			a := c.Args[1:]
			if len(a) == 0 {
				return "", usage(op, "value ?value ...?")
			}
			if len(a) == 1 {
				if op == "-" {
					v, err := unaryOp("-", strVal(a[0]))
					return v.String(), err
				}
				v, err := binaryOp("/", numVal(floatNum(1)), strVal(a[0]))
				return v.String(), err
			}
			acc := strVal(a[0])
			for _, x := range a[1:] {
				v, err := binaryOp(op, acc, strVal(x))
				if err != nil {
					return "", err
				}
				acc = v
			}
			return acc.String(), nil
		})
	}
	for _, op := range []string{"%", "<<", ">>", "!=", "ne", "in", "ni"} {
		op := op
		in.Register("tcl::mathop::"+op, func(in *Interp, c *Call) (string, error) {
			if len(c.Args) != 3 {
				return "", usage(op, "x y")
			}
			v, err := binaryOp(op, strVal(c.Args[1]), strVal(c.Args[2]))
			return v.String(), err
		})
	}
	for _, op := range []string{"~", "!"} {
		op := op
		in.Register("tcl::mathop::"+op, func(in *Interp, c *Call) (string, error) {
			if len(c.Args) != 2 {
				return "", usage(op, map[string]string{"!": "boolean", "~": "integer"}[op])
			}
			v, err := unaryOp(op, strVal(c.Args[1]))
			return v.String(), err
		})
	}
	for _, op := range []string{"<", ">", "<=", ">=", "==", "eq", "lt", "le", "gt", "ge"} {
		op := op
		in.Register("tcl::mathop::"+op, func(in *Interp, c *Call) (string, error) {
			a := c.Args[1:]
			res := true
			for i := 0; i+1 < len(a); i++ {
				v, err := binaryOp(op, strVal(a[i]), strVal(a[i+1]))
				if err != nil {
					return "", err
				}
				if b, _ := v.boolean(); !b {
					res = false
					break
				}
			}
			return boolStr(res), nil
		})
	}
}

// isNumberWord reports whether a bare word is a number name rather than a
// boolean one ("inf", "nan").
func isNumberWord(w string) bool {
	_, ok := parseNumber(w)
	return ok
}

// badBool is the error for a value that is not a boolean. A string that is
// a list of several elements is reported as "a list".
func badBool(s string) *Exception {
	if l, err := SplitList(s); err == nil && len(l) > 1 {
		return errorf("expected boolean value but got a list")
	}
	return errorf("expected boolean value but got %q", s)
}

// literalCmdWord reports whether the command name of c was a literal word, as
// a compiled command's is.
func literalCmdWord(c *Call) bool {
	w := c.Word(0)
	if w == nil {
		return false
	}
	_, ok := w.Literal()
	return ok
}
