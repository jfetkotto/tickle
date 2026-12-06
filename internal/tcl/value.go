// Package tcl is a sandboxed Tcl interpreter for evaluating UPF scripts.
// Every value is a string, as in Tcl's own semantics; numbers and lists are
// parsed from and formatted to strings on demand. There is no file, process
// or network access except through the host's Resolver, and every evaluation
// is bounded by step and depth limits.
package tcl

import (
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jfetkotto/upfparse/internal/tcl/parse"
)

// numKind says which field of a num is in use.
type numKind int

const (
	kInt numKind = iota
	kBig
	kFloat
)

// num is a Tcl number: a 64-bit integer, an arbitrary precision integer
// (integers overflow into these, as in Tcl 8.5 and later) or a double.
type num struct {
	k numKind
	i int64
	b *big.Int
	f float64
}

func intNum(i int64) num     { return num{k: kInt, i: i} }
func floatNum(f float64) num { return num{k: kFloat, f: f} }

// bigNum normalises b: a value that fits in int64 becomes a kInt.
func bigNum(b *big.Int) num {
	if b.IsInt64() {
		return intNum(b.Int64())
	}
	return num{k: kBig, b: b}
}

func (n num) isInt() bool { return n.k == kInt || n.k == kBig }

func (n num) big() *big.Int {
	if n.k == kBig {
		return n.b
	}
	return big.NewInt(n.i)
}

func (n num) float() float64 {
	switch n.k {
	case kInt:
		return float64(n.i)
	case kBig:
		f, _ := new(big.Float).SetInt(n.b).Float64()
		return f
	}
	return n.f
}

func (n num) String() string {
	switch n.k {
	case kInt:
		return strconv.FormatInt(n.i, 10)
	case kBig:
		return n.b.String()
	}
	return formatFloat(n.f)
}

// formatFloat prints f the way Tcl does: the shortest text that reads back
// as the same double, with ".0" added to a whole number so it still looks
// like a double, and an exponent only outside 1e-4 to 1e17.
func formatFloat(f float64) string {
	switch {
	case math.IsInf(f, 1):
		return "Inf"
	case math.IsInf(f, -1):
		return "-Inf"
	case math.IsNaN(f):
		return "NaN"
	}
	e := strconv.FormatFloat(f, 'e', -1, 64)
	idx := strings.IndexByte(e, 'e')
	exp, _ := strconv.Atoi(e[idx+1:])
	var s string
	if exp < -4 || exp >= 17 {
		mant := e[:idx]
		sign := "+"
		if exp < 0 {
			sign = "-"
			exp = -exp
		}
		s = mant + "e" + sign + strconv.Itoa(exp)
		return s
	}
	s = strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.ContainsAny(s, ".") {
		s += ".0"
	}
	return s
}

// isTclSpace is the whitespace Tcl trims around numbers and splits lists on.
func isTclSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f'
}

// parseNumber reads s as a Tcl number: decimal, 0x, 0o and 0b integers (with
// "_" between digits, as in Tcl 9), and doubles including Inf and NaN.
// Surrounding whitespace is allowed. It reports false for anything else.
func parseNumber(s string) (num, bool) {
	s = strings.TrimFunc(s, func(r rune) bool { return r < utf8.RuneSelf && isTclSpace(byte(r)) })
	if s == "" {
		return num{}, false
	}
	body := s
	neg := false
	if body[0] == '+' || body[0] == '-' {
		neg = body[0] == '-'
		body = body[1:]
		if body == "" {
			return num{}, false
		}
	}
	base := 10
	digits := body
	if len(body) > 2 && body[0] == '0' {
		switch body[1] {
		case 'x', 'X':
			base, digits = 16, body[2:]
		case 'o', 'O':
			base, digits = 8, body[2:]
		case 'b', 'B':
			base, digits = 2, body[2:]
		case 'd', 'D':
			if validDigits(body[2:], 10) {
				digits = body[2:]
			}
		}
	}
	if validDigits(digits, base) {
		b, ok := new(big.Int).SetString(strings.ReplaceAll(digits, "_", ""), base)
		if ok {
			if neg {
				b.Neg(b)
			}
			return bigNum(b), true
		}
	}
	if base != 10 {
		return num{}, false
	}
	switch strings.ToLower(body) {
	case "inf", "infinity":
		if neg {
			return floatNum(math.Inf(-1)), true
		}
		return floatNum(math.Inf(1)), true
	case "nan":
		return floatNum(math.NaN()), true
	}
	if !looksLikeFloat(body) {
		return num{}, false
	}
	f, err := strconv.ParseFloat(strings.ReplaceAll(body, "_", ""), 64)
	if err != nil && !math.IsInf(f, 0) {
		return num{}, false
	}
	if f == 0 {
		// Tcl reads anything from the 17 digit form of half the smallest
		// denormal upwards as that denormal rather than rounding it to zero.
		if bf, _, err := big.ParseFloat(strings.ReplaceAll(body, "_", ""), 10, 200, big.ToNearestEven); err == nil && bf.Cmp(halfMinDenormal) >= 0 {
			f = math.SmallestNonzeroFloat64
		}
	}
	if neg {
		f = -f
	}
	return floatNum(f), true
}

var halfMinDenormal, _, _ = big.ParseFloat("2.4703282292062327e-324", 10, 200, big.ToNearestEven)

func validDigits(s string, base int) bool {
	if s == "" || s[0] == '_' || s[len(s)-1] == '_' {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		var d int
		switch {
		case c >= '0' && c <= '9':
			d = int(c - '0')
		case c >= 'a' && c <= 'f':
			d = int(c-'a') + 10
		case c >= 'A' && c <= 'F':
			d = int(c-'A') + 10
		case c == '_' && s[i-1] != '_':
			continue
		default:
			return false
		}
		if d >= base {
			return false
		}
	}
	return true
}

// looksLikeFloat accepts digits with an optional point and exponent, which is
// the shape strconv.ParseFloat would also take as hex, "inf" or "nan".
func looksLikeFloat(s string) bool {
	i, digits := 0, 0
	for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '_') {
		i++
		digits++
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '_') {
			i++
			digits++
		}
	}
	if digits == 0 {
		return false
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		d := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
			d++
		}
		if d == 0 {
			return false
		}
	}
	return i == len(s)
}

// parseBool reads a Tcl boolean: a number (nonzero is true) or one of the
// words true/false/yes/no/on/off, in any case.
func parseBool(s string) (val, ok bool) {
	if t := strings.ToLower(s); t != "" {
		// Any unambiguous abbreviation of a boolean word counts.
		for _, w := range [...]struct {
			word string
			b    bool
		}{{"true", true}, {"yes", true}, {"on", true}, {"false", false}, {"no", false}, {"off", false}} {
			if strings.HasPrefix(w.word, t) {
				// "o" starts both "on" and "off".
				if t == "o" {
					break
				}
				return w.b, true
			}
		}
	}
	if n, ok := parseNumber(strings.ToLower(s)); ok {
		if n.k == kFloat {
			return n.f != 0, true
		}
		return !(n.k == kInt && n.i == 0), true
	}
	return false, false
}

// SplitList splits a Tcl list into its elements, resolving braces, quotes and
// backslashes, or reports why it is not a well formed list.
func SplitList(s string) ([]string, error) {
	var out []string
	i := 0
	for {
		for i < len(s) && isTclSpace(s[i]) {
			i++
		}
		if i >= len(s) {
			return out, nil
		}
		switch s[i] {
		case '{':
			depth, j := 1, i+1
			var sb strings.Builder
			for j < len(s) && depth > 0 {
				c := s[j]
				switch {
				case c == '\\' && j+1 < len(s):
					sb.WriteByte(c)
					sb.WriteByte(s[j+1])
					j += 2
					continue
				case c == '{':
					depth++
				case c == '}':
					depth--
					if depth == 0 {
						j++
						continue
					}
				}
				sb.WriteByte(c)
				j++
			}
			if depth > 0 {
				return nil, listErr("BRACE", "unmatched open brace in list")
			}
			if j < len(s) && !isTclSpace(s[j]) {
				return nil, listErr("JUNK", "list element in braces followed by %q instead of space", restOfElement(s[j:]))
			}
			out = append(out, sb.String())
			i = j
		case '"':
			var sb strings.Builder
			j := i + 1
			closed := false
			for j < len(s) {
				c := s[j]
				if c == '\\' {
					r, nj := parse.Backslash(s, j)
					sb.WriteString(r)
					j = nj
					continue
				}
				if c == '"' {
					closed = true
					j++
					break
				}
				sb.WriteByte(c)
				j++
			}
			if !closed {
				return nil, listErr("QUOTE", "unmatched open quote in list")
			}
			if j < len(s) && !isTclSpace(s[j]) {
				return nil, listErr("JUNK", "list element in quotes followed by %q instead of space", restOfElement(s[j:]))
			}
			out = append(out, sb.String())
			i = j
		default:
			var sb strings.Builder
			j := i
			for j < len(s) && !isTclSpace(s[j]) {
				if s[j] == '\\' {
					r, nj := parse.Backslash(s, j)
					sb.WriteString(r)
					j = nj
					continue
				}
				sb.WriteByte(s[j])
				j++
			}
			out = append(out, sb.String())
			i = j
		}
	}
}

// QuoteElement formats one list element so that SplitList returns it
// unchanged. first says it is the first element of the list, which Tcl quotes
// when it starts with "#" so the list stays safe to evaluate as a command.
func QuoteElement(s string, first bool) string {
	if s == "" {
		return "{}"
	}
	// braceTrigger: characters that make an element need quoting and for which
	// braces are the preferred form. escOnly: characters that need quoting but
	// are never helped by braces (Tcl backslashes them).
	braceTrigger := (first && s[0] == '#') || s[0] == '{' || s[0] == '"'
	escOnly := false
	braceOK := true
	depth := 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '{':
			depth++
		case '}':
			depth--
			if depth < 0 {
				braceOK = false
			}
		case '\\':
			braceTrigger = true
			if i+1 >= len(s) || s[i+1] == '\n' {
				braceOK = false
			} else {
				i++ // the escaped character does not count for brace balance
			}
		case ' ', '\t', '\n', '\r', '\v', '\f', '[', '$', ';':
			braceTrigger = true
		case '"', ']':
			escOnly = true
		}
	}
	if depth != 0 {
		braceOK = false
	}
	if !braceTrigger && !escOnly && braceOK {
		return s
	}
	if braceOK && braceTrigger {
		return "{" + s + "}"
	}
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '\n':
			sb.WriteString(`\n`)
		case '\t':
			sb.WriteString(`\t`)
		case '\r':
			sb.WriteString(`\r`)
		case '\v':
			sb.WriteString(`\v`)
		case '\f':
			sb.WriteString(`\f`)
		case ' ', '[', ']', '$', ';', '"', '{', '}', '\\':
			sb.WriteByte('\\')
			sb.WriteByte(c)
		default:
			if i == 0 && c == '#' && first {
				sb.WriteByte('\\')
			}
			sb.WriteByte(c)
		}
	}
	return sb.String()
}

// JoinList formats elements as a canonical Tcl list.
func JoinList(elems []string) string {
	var sb strings.Builder
	for i, e := range elems {
		if i > 0 {
			sb.WriteByte(' ')
		}
		sb.WriteString(QuoteElement(e, i == 0))
	}
	return sb.String()
}

// restOfElement is the text up to the next whitespace, which Tcl quotes in
// its "followed by" list error messages.
func restOfElement(s string) string {
	for i := 0; i < len(s); i++ {
		if isTclSpace(s[i]) {
			return s[:i]
		}
	}
	return s
}

// FormatFloat formats f as Tcl prints a double, for hosts that register
// commands returning numbers.
func FormatFloat(f float64) string { return formatFloat(f) }

func listErr(code, format string, args ...any) *Exception {
	e := errorf(format, args...)
	e.ErrorCode = "TCL VALUE LIST " + code
	return e
}
