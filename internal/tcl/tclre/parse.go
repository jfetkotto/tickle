// Package tclre is a backtracking implementation of Tcl's advanced regular
// expressions (AREs), with Henry Spencer's rules for choosing the longest or
// shortest overall match. Positions are indices into a []rune.
package tclre

import (
	"unicode"
)

// Flags are the compile options of the regexp command.
type Flags struct {
	NoCase     bool
	LineStop   bool // . and [^...] do not match a newline
	LineAnchor bool // ^ and $ match at newlines
	Expanded   bool
}

// Error is a compile error with Tcl's wording.
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

var (
	errBadRpt  = &Error{"invalid quantifier operand"}
	errParen   = &Error{"parentheses () not balanced"}
	errBrack   = &Error{"brackets [] not balanced"}
	errBrace   = &Error{"braces {} not balanced"}
	errBadBr   = &Error{"invalid repetition count(s)"}
	errRange   = &Error{"invalid character range"}
	errEscape  = &Error{"invalid escape \\ sequence"}
	errSubreg  = &Error{"invalid backreference number"}
	errCType   = &Error{"invalid character class"}
	errCollate = &Error{"invalid collating element"}
	errBadOpt  = &Error{"invalid embedded option"}
	errBadPat  = &Error{"invalid regular expression"}
	errMemory  = &Error{"out of memory"}
	errColors  = &Error{"too many colors"}
	errTooBig  = &Error{"regular expression is too complex"}
)

type kind uint8

const (
	kEmpty kind = iota
	kLit
	kAny
	kSet
	kCat
	kAlt
	kRepeat
	kGroup
	kBackref
	kAssert
	kLook
)

type assertKind uint8

const (
	aBOL assertKind = iota
	aEOL
	aStart // \A
	aEnd   // \Z
	aWordStart
	aWordEnd
	aWordBound
	aNotWordBound
)

type node struct {
	kind   kind
	r      rune
	set    *charSet
	subs   []*node
	sub    *node
	min    int
	max    int // -1 for unbounded
	greedy bool
	idx    int
	neg    bool
	assert assertKind
}

type rng struct{ lo, hi rune }

type charSet struct {
	neg     bool
	ranges  []rng
	classes []func(rune) bool
}

// Regexp is a compiled expression.
type Regexp struct {
	root     *node
	nsub     int
	fold     bool
	lineStop bool
	lineAnch bool
	longest  bool
	literal  []rune // set for a "***=" director
	anchored bool
	info     uint
}

// Info flag bits, in the order Tcl lists them.
const (
	InfoBackref = 1 << iota
	InfoLookahead
	InfoBounds
	InfoBraces
	InfoBSAlnum
	InfoPBotch
	InfoBBS
	InfoNonPosix
	InfoUnspec
	InfoUnport
	InfoLocale
	InfoEmptyMatch
	InfoImpossible
	InfoShortest
)

var infoNames = []string{"REG_UBACKREF", "REG_ULOOKAHEAD", "REG_UBOUNDS", "REG_UBRACES", "REG_UBSALNUM",
	"REG_UPBOTCH", "REG_UBBS", "REG_UNONPOSIX", "REG_UUNSPEC", "REG_UUNPORT", "REG_ULOCALE",
	"REG_UEMPTYMATCH", "REG_UIMPOSSIBLE", "REG_USHORTEST"}

// InfoFlags names the info bits of the expression, as regexp -about lists them.
func (r *Regexp) InfoFlags() []string {
	var out []string
	for i, n := range infoNames {
		if r.info&(1<<uint(i)) != 0 {
			out = append(out, n)
		}
	}
	return out
}

// NumSubexp is the number of capture groups.
func (r *Regexp) NumSubexp() int { return r.nsub }

type parser struct {
	src      []rune
	pos      int
	nsub     int
	expanded bool
	re       *Regexp
	maxRef   int
	firstQ   *node
}

// Compile parses pat.
func Compile(pat string, f Flags) (*Regexp, error) {
	re := &Regexp{fold: f.NoCase, lineStop: f.LineStop, lineAnch: f.LineAnchor}
	p := &parser{src: []rune(pat), expanded: f.Expanded, re: re}
	// Director prefixes.
	if len(p.src) >= 4 && string(p.src[:3]) == "***" {
		switch p.src[3] {
		case '=':
			re.literal = p.src[4:]
			re.longest = true
			re.info |= InfoNonPosix
			re.root = &node{kind: kEmpty}
			return re, nil
		case ':':
			p.pos = 4
			re.info |= InfoNonPosix
		}
	}
	// Embedded options at the start.
	if p.pos+1 < len(p.src) && p.src[p.pos] == '(' && p.src[p.pos+1] == '?' {
		if err := p.options(); err != nil {
			return nil, err
		}
	}
	root, err := p.alt(0)
	if err != nil {
		return nil, err
	}
	if p.pos < len(p.src) {
		return nil, errParen
	}
	if p.maxRef > p.nsub {
		return nil, errSubreg
	}
	if distinctLits(root, map[rune]bool{}) > 30000 {
		return nil, errColors
	}
	if size(root) > 16000 {
		return nil, errMemory
	}
	re.root, re.nsub = root, p.nsub
	re.longest = p.firstQ == nil || p.firstQ.greedy
	if !re.longest {
		re.info |= InfoShortest
	}
	if minLen(root) == 0 {
		re.info |= InfoEmptyMatch
	}
	if root.kind == kAssert && root.assert == aStart || (root.kind == kCat && len(root.subs) > 0 && root.subs[0].kind == kAssert && root.subs[0].assert == aStart) {
		re.anchored = true
	}
	return re, nil
}

// options reads a leading (?letters) group.
func (p *parser) options() error {
	i := p.pos + 2
	var letters []rune
	for i < len(p.src) && p.src[i] != ')' {
		c := p.src[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return nil // not an option group, a normal (?: ...
		}
		letters = append(letters, c)
		i++
	}
	if i >= len(p.src) || len(letters) == 0 {
		if i >= len(p.src) && len(letters) > 0 {
			return errBadOpt
		}
		return nil
	}
	for _, c := range letters {
		switch c {
		case 'i':
			p.re.fold = true
		case 'c':
			p.re.fold = false
		case 'x':
			p.expanded = true
		case 't':
			p.expanded = false
		case 's':
			p.re.lineStop, p.re.lineAnch = false, false
		case 'n', 'm':
			p.re.lineStop, p.re.lineAnch = true, true
		case 'p':
			p.re.lineStop, p.re.lineAnch = true, false
		case 'w':
			p.re.lineStop, p.re.lineAnch = false, true
		case 'b', 'e', 'q':
			return errBadOpt
		default:
			return errBadOpt
		}
	}
	p.re.info |= InfoNonPosix
	p.pos = i + 1
	return nil
}

func (p *parser) more() bool { return p.pos < len(p.src) }

func (p *parser) skipSpace() {
	if !p.expanded {
		return
	}
	for p.more() {
		c := p.src[p.pos]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			p.pos++
		} else if c == '#' {
			for p.more() && p.src[p.pos] != '\n' {
				p.pos++
			}
		} else {
			return
		}
	}
}

func (p *parser) alt(depth int) (*node, error) {
	var branches []*node
	for {
		b, err := p.branch(depth)
		if err != nil {
			return nil, err
		}
		branches = append(branches, b)
		if p.more() && p.src[p.pos] == '|' {
			p.pos++
			continue
		}
		break
	}
	if len(branches) == 1 {
		return branches[0], nil
	}
	return &node{kind: kAlt, subs: branches}, nil
}

func (p *parser) branch(depth int) (*node, error) {
	var items []*node
	for {
		p.skipSpace()
		if !p.more() {
			break
		}
		c := p.src[p.pos]
		if c == '|' {
			break
		}
		if c == ')' {
			if depth == 0 {
				return nil, errParen
			}
			break
		}
		atom, err := p.atom(depth)
		if err != nil {
			return nil, err
		}
		atom, err = p.quantify(atom)
		if err != nil {
			return nil, err
		}
		items = append(items, atom)
	}
	switch len(items) {
	case 0:
		return &node{kind: kEmpty}, nil
	case 1:
		return items[0], nil
	}
	return &node{kind: kCat, subs: items}, nil
}

func isQuantStart(p *parser) bool {
	if !p.more() {
		return false
	}
	switch c := p.src[p.pos]; c {
	case '*', '+', '?':
		return true
	case '{':
		return p.pos+1 < len(p.src) && p.src[p.pos+1] >= '0' && p.src[p.pos+1] <= '9'
	}
	return false
}

func (p *parser) quantify(atom *node) (*node, error) {
	p.skipSpace()
	if !isQuantStart(p) {
		return atom, nil
	}
	if atom.kind == kAssert || atom.kind == kLook {
		return nil, errBadRpt
	}
	min, max := 0, -1
	c := p.src[p.pos]
	p.pos++
	switch c {
	case '*':
	case '+':
		min = 1
	case '?':
		max = 1
	case '{':
		p.re.info |= InfoBounds
		m, ok := p.number()
		if !ok {
			return nil, errBadBr
		}
		min, max = m, m
		if p.more() && p.src[p.pos] == ',' {
			p.pos++
			if p.more() && p.src[p.pos] >= '0' && p.src[p.pos] <= '9' {
				n, _ := p.number()
				max = n
			} else {
				max = -1
			}
		}
		if !p.more() || p.src[p.pos] != '}' {
			return nil, errBrace
		}
		p.pos++
		if min > 255 || max > 255 || (max >= 0 && min > max) {
			return nil, errBadBr
		}
	}
	greedy := true
	if p.more() && p.src[p.pos] == '?' {
		greedy = false
		p.pos++
		p.re.info |= InfoNonPosix
	}
	p.skipSpace()
	if isQuantStart(p) {
		return nil, errBadRpt
	}
	n := &node{kind: kRepeat, sub: atom, min: min, max: max, greedy: greedy}
	if p.firstQ == nil && min != max {
		p.firstQ = n
	}
	return n, nil
}

func (p *parser) number() (int, bool) {
	n, any := 0, false
	for p.more() && p.src[p.pos] >= '0' && p.src[p.pos] <= '9' {
		n = n*10 + int(p.src[p.pos]-'0')
		if n > 100000 {
			n = 100000
		}
		p.pos++
		any = true
	}
	return n, any
}

func (p *parser) atom(depth int) (*node, error) {
	c := p.src[p.pos]
	switch c {
	case '*', '+', '?':
		return nil, errBadRpt
	case '(':
		return p.group(depth)
	case '[':
		return p.bracket()
	case '.':
		p.pos++
		return &node{kind: kAny}, nil
	case '^':
		p.pos++
		return &node{kind: kAssert, assert: aBOL}, nil
	case '$':
		p.pos++
		return &node{kind: kAssert, assert: aEOL}, nil
	case '\\':
		return p.escape()
	case '{':
		if p.pos+1 < len(p.src) && p.src[p.pos+1] >= '0' && p.src[p.pos+1] <= '9' {
			return nil, errBadRpt
		}
	}
	p.pos++
	return &node{kind: kLit, r: c}, nil
}

func (p *parser) group(depth int) (*node, error) {
	p.pos++ // (
	capture := true
	var look *node
	if p.more() && p.src[p.pos] == '?' {
		p.pos++
		if !p.more() {
			return nil, errBadRpt
		}
		switch p.src[p.pos] {
		case ':':
			capture = false
			p.pos++
		case '=', '!':
			look = &node{kind: kLook, neg: p.src[p.pos] == '!'}
			p.pos++
			capture = false
			p.re.info |= InfoLookahead | InfoNonPosix
		default:
			return nil, errBadRpt
		}
	}
	idx := 0
	if capture {
		p.nsub++
		idx = p.nsub
	}
	sub, err := p.alt(depth + 1)
	if err != nil {
		return nil, err
	}
	if !p.more() || p.src[p.pos] != ')' {
		return nil, errParen
	}
	p.pos++
	switch {
	case look != nil:
		look.sub = sub
		return look, nil
	case capture:
		return &node{kind: kGroup, sub: sub, idx: idx}, nil
	}
	if sub.kind == kRepeat || sub.kind == kCat || sub.kind == kAlt {
		// keep a wrapper so a quantifier applies to the whole group
		return &node{kind: kCat, subs: []*node{sub}}, nil
	}
	return sub, nil
}

func hexVal(r rune) int {
	switch {
	case r >= '0' && r <= '9':
		return int(r - '0')
	case r >= 'a' && r <= 'f':
		return int(r-'a') + 10
	case r >= 'A' && r <= 'F':
		return int(r-'A') + 10
	}
	return -1
}

// escapeRune reads the character escapes shared by brackets and the main
// syntax. It returns ok=false when the escape is not a plain character.
func (p *parser) charEscape(c rune) (rune, bool, error) {
	switch c {
	case 'a':
		return 7, true, nil
	case 'b':
		return 8, true, nil
	case 'e':
		return 27, true, nil
	case 'f':
		return 12, true, nil
	case 'n':
		return 10, true, nil
	case 'r':
		return 13, true, nil
	case 't':
		return 9, true, nil
	case 'v':
		return 11, true, nil
	case 'c':
		if !p.more() {
			return 0, false, errEscape
		}
		x := p.src[p.pos]
		p.pos++
		return x & 31, true, nil
	case 'u', 'U':
		max := 4
		if c == 'U' {
			max = 8
		}
		v, n := 0, 0
		for n < max && p.more() && hexVal(p.src[p.pos]) >= 0 {
			v = v*16 + hexVal(p.src[p.pos])
			p.pos++
			n++
		}
		if n == 0 {
			return 0, false, errEscape
		}
		if v > unicode.MaxRune {
			return 0, false, errEscape
		}
		return rune(v), true, nil
	case 'x':
		v, n := 0, 0
		for p.more() && hexVal(p.src[p.pos]) >= 0 {
			v = v*16 + hexVal(p.src[p.pos])
			if v > unicode.MaxRune {
				return 0, false, errEscape
			}
			p.pos++
			n++
		}
		if n == 0 {
			return 0, false, errEscape
		}
		return rune(v), true, nil
	case '0':
		v := 0
		for n := 0; n < 2 && p.more() && p.src[p.pos] >= '0' && p.src[p.pos] <= '7'; n++ {
			v = v*8 + int(p.src[p.pos]-'0')
			p.pos++
		}
		return rune(v), true, nil
	}
	return 0, false, nil
}

func (p *parser) escape() (*node, error) {
	p.pos++ // backslash
	if !p.more() {
		return nil, errEscape
	}
	c := p.src[p.pos]
	p.pos++
	switch c {
	case 'd', 'D', 's', 'S', 'w', 'W':
		p.re.info |= InfoNonPosix
		return &node{kind: kSet, set: shorthand(c)}, nil
	case 'A':
		p.re.info |= InfoNonPosix
		return &node{kind: kAssert, assert: aStart}, nil
	case 'Z':
		p.re.info |= InfoNonPosix
		return &node{kind: kAssert, assert: aEnd}, nil
	case 'm':
		p.re.info |= InfoNonPosix
		return &node{kind: kAssert, assert: aWordStart}, nil
	case 'M':
		p.re.info |= InfoNonPosix
		return &node{kind: kAssert, assert: aWordEnd}, nil
	case 'y':
		p.re.info |= InfoNonPosix
		return &node{kind: kAssert, assert: aWordBound}, nil
	case 'Y':
		p.re.info |= InfoNonPosix
		return &node{kind: kAssert, assert: aNotWordBound}, nil
	case 'B':
		return &node{kind: kLit, r: '\\'}, nil
	case '1', '2', '3', '4', '5', '6', '7', '8', '9':
		start := p.pos - 1
		n := int(c - '0')
		end := p.pos
		for end < len(p.src) && p.src[end] >= '0' && p.src[end] <= '9' && n < 1000 {
			n = n*10 + int(p.src[end]-'0')
			end++
		}
		if end-start == 1 || n <= p.nsub {
			p.pos = end
			if n > p.maxRef {
				p.maxRef = n
			}
			p.re.info |= InfoBackref | InfoNonPosix
			return &node{kind: kBackref, idx: n}, nil
		}
		// octal escape
		v, k := 0, 0
		p.pos = start
		for k < 3 && p.more() && p.src[p.pos] >= '0' && p.src[p.pos] <= '7' {
			v = v*8 + int(p.src[p.pos]-'0')
			p.pos++
			k++
		}
		if k == 0 {
			return nil, errEscape
		}
		return &node{kind: kLit, r: rune(v)}, nil
	}
	if r, ok, err := p.charEscape(c); err != nil {
		return nil, err
	} else if ok {
		p.re.info |= InfoNonPosix
		return &node{kind: kLit, r: r}, nil
	}
	if c < 128 && (c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
		return nil, errEscape
	}
	return &node{kind: kLit, r: c}, nil
}

func isWord(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

func shorthand(c rune) *charSet {
	switch c {
	case 'd':
		return &charSet{classes: []func(rune) bool{unicode.IsDigit}}
	case 'D':
		return &charSet{neg: true, classes: []func(rune) bool{unicode.IsDigit}}
	case 's':
		return &charSet{classes: []func(rune) bool{unicode.IsSpace}}
	case 'S':
		return &charSet{neg: true, classes: []func(rune) bool{unicode.IsSpace}}
	case 'w':
		return &charSet{classes: []func(rune) bool{isWord}}
	}
	return &charSet{neg: true, classes: []func(rune) bool{isWord}}
}

var classFuncs = map[string]func(rune) bool{
	"alpha":  unicode.IsLetter,
	"digit":  unicode.IsDigit,
	"alnum":  func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) },
	"upper":  unicode.IsUpper,
	"lower":  unicode.IsLower,
	"space":  unicode.IsSpace,
	"blank":  func(r rune) bool { return r == ' ' || r == '\t' || unicode.Is(unicode.Zs, r) },
	"punct":  unicode.IsPunct,
	"graph":  func(r rune) bool { return unicode.IsGraphic(r) && !unicode.IsSpace(r) },
	"print":  func(r rune) bool { return unicode.IsGraphic(r) },
	"cntrl":  unicode.IsControl,
	"xdigit": func(r rune) bool { return hexVal(r) >= 0 && r < 128 },
	"ascii":  func(r rune) bool { return r < 128 },
	"word":   isWord,
}

var collNames = map[string]rune{
	"NUL": 0, "tab": 9, "newline": 10, "vertical-tab": 11, "form-feed": 12, "carriage-return": 13,
	"space": ' ', "exclamation-mark": '!', "quotation-mark": '"', "number-sign": '#',
	"dollar-sign": '$', "percent-sign": '%', "ampersand": '&', "apostrophe": '\'',
	"left-parenthesis": '(', "right-parenthesis": ')', "asterisk": '*', "plus-sign": '+',
	"comma": ',', "hyphen": '-', "hyphen-minus": '-', "period": '.', "full-stop": '.',
	"slash": '/', "solidus": '/', "zero": '0', "one": '1', "two": '2', "three": '3', "four": '4',
	"five": '5', "six": '6', "seven": '7', "eight": '8', "nine": '9', "colon": ':',
	"semicolon": ';', "less-than-sign": '<', "equals-sign": '=', "greater-than-sign": '>',
	"question-mark": '?', "commercial-at": '@', "left-square-bracket": '[', "backslash": '\\',
	"reverse-solidus": '\\', "right-square-bracket": ']', "circumflex": '^', "circumflex-accent": '^',
	"underscore": '_', "low-line": '_', "grave-accent": '`', "left-brace": '{', "left-curly-bracket": '{',
	"vertical-line": '|', "right-brace": '}', "right-curly-bracket": '}', "tilde": '~', "DEL": 127,
}

func (p *parser) bracket() (*node, error) {
	rest := string(p.src[p.pos:])
	if len(rest) >= 7 && (rest[:7] == "[[:<:]]" || rest[:7] == "[[:>:]]") {
		p.pos += 7
		if rest[3] == '<' {
			return &node{kind: kAssert, assert: aWordStart}, nil
		}
		return &node{kind: kAssert, assert: aWordEnd}, nil
	}
	p.pos++
	set := &charSet{}
	if p.more() && p.src[p.pos] == '^' {
		set.neg = true
		p.pos++
	}
	first := true
	for {
		if !p.more() {
			return nil, errBrack
		}
		c := p.src[p.pos]
		if c == ']' && !first {
			p.pos++
			break
		}
		first = false
		lo, isChar, err := p.bracketItem(set)
		if err != nil {
			return nil, err
		}
		if !isChar {
			continue
		}
		// a range?
		if p.pos+1 < len(p.src) && p.src[p.pos] == '-' && p.src[p.pos+1] != ']' {
			p.pos++
			hi, hiChar, err := p.bracketItem(nil)
			if err != nil {
				return nil, err
			}
			if !hiChar || hi < lo {
				return nil, errRange
			}
			set.ranges = append(set.ranges, rng{lo, hi})
			continue
		}
		set.ranges = append(set.ranges, rng{lo, lo})
	}
	return &node{kind: kSet, set: set}, nil
}

// bracketItem reads one element of a bracket expression. A single character
// is returned with isChar set; classes are added to set (nil set means a
// class is not allowed here).
func (p *parser) bracketItem(set *charSet) (r rune, isChar bool, err error) {
	c := p.src[p.pos]
	if c == '[' && p.pos+1 < len(p.src) {
		d := p.src[p.pos+1]
		if d == ':' || d == '.' || d == '=' {
			end := -1
			for j := p.pos + 2; j+1 < len(p.src); j++ {
				if p.src[j] == d && p.src[j+1] == ']' {
					end = j
					break
				}
			}
			if end < 0 {
				return 0, false, errBrack
			}
			name := string(p.src[p.pos+2 : end])
			p.pos = end + 2
			switch d {
			case ':':
				f, ok := classFuncs[name]
				if !ok {
					return 0, false, errCType
				}
				if set == nil {
					return 0, false, errRange
				}
				set.classes = append(set.classes, f)
				return 0, false, nil
			default:
				rs := []rune(name)
				if len(rs) == 1 {
					return rs[0], true, nil
				}
				if v, ok := collNames[name]; ok && d == '.' {
					return v, true, nil
				}
				return 0, false, errCollate
			}
		}
	}
	p.pos++
	if c != '\\' {
		return c, true, nil
	}
	if !p.more() {
		return 0, false, errEscape
	}
	e := p.src[p.pos]
	p.pos++
	switch e {
	case 'd', 'D', 's', 'S', 'w', 'W':
		if set == nil {
			return 0, false, errRange
		}
		sh := shorthand(e)
		if sh.neg {
			f := sh.classes[0]
			set.classes = append(set.classes, func(r rune) bool { return !f(r) })
		} else {
			set.classes = append(set.classes, sh.classes...)
		}
		return 0, false, nil
	}
	if v, ok, err := p.charEscape(e); err != nil {
		return 0, false, err
	} else if ok {
		return v, true, nil
	}
	if e < 128 && (e >= 'a' && e <= 'z' || e >= 'A' && e <= 'Z' || e >= '0' && e <= '9') {
		return 0, false, errEscape
	}
	return e, true, nil
}

func minLen(n *node) int {
	switch n.kind {
	case kLit, kAny, kSet:
		return 1
	case kCat:
		t := 0
		for _, s := range n.subs {
			t += minLen(s)
		}
		return t
	case kAlt:
		m := -1
		for _, s := range n.subs {
			if l := minLen(s); m < 0 || l < m {
				m = l
			}
		}
		return m
	case kRepeat:
		return n.min * minLen(n.sub)
	case kGroup:
		return minLen(n.sub)
	}
	return 0
}

// size is the number of atoms in n, not counting repetition.
func size(n *node) int {
	switch n.kind {
	case kLit, kAny, kSet:
		return 1
	case kCat, kAlt:
		t := 0
		for _, s := range n.subs {
			t += size(s)
		}
		return t
	case kRepeat, kGroup, kLook:
		return size(n.sub)
	}
	return 0
}

func distinctLits(n *node, seen map[rune]bool) int {
	switch n.kind {
	case kLit:
		seen[n.r] = true
	case kCat, kAlt:
		for _, s := range n.subs {
			distinctLits(s, seen)
		}
	case kRepeat, kGroup, kLook:
		distinctLits(n.sub, seen)
	}
	return len(seen)
}
