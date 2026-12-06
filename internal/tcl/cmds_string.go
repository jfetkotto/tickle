package tcl

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

func registerStrings(in *Interp) {
	in.Register("string", cmdString)
}

func cmdString(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgs("string subcommand ?arg ...?")
	}
	sub, a := c.Args[1], c.Args[2:]
	need := func(min, max int, usage string) error {
		if len(a) < min || (max >= 0 && len(a) > max) {
			return wrongArgs("string " + sub + " " + usage)
		}
		return nil
	}
	switch sub {
	case "length":
		if err := need(1, 1, "string"); err != nil {
			return "", err
		}
		return strconv.Itoa(utf8.RuneCountInString(a[0])), nil
	case "index":
		if err := need(2, 2, "string charIndex"); err != nil {
			return "", err
		}
		r := []rune(a[0])
		i, err := parseIndex(a[1], len(r))
		if err != nil {
			return "", err
		}
		if i < 0 || i >= len(r) {
			return "", nil
		}
		return string(r[i]), nil
	case "range":
		if err := need(3, 3, "string first last"); err != nil {
			return "", err
		}
		r := []rune(a[0])
		f, err := parseIndex(a[1], len(r))
		if err != nil {
			return "", err
		}
		l, err := parseIndex(a[2], len(r))
		if err != nil {
			return "", err
		}
		if f < 0 {
			f = 0
		}
		if l >= len(r) {
			l = len(r) - 1
		}
		if f > l {
			return "", nil
		}
		return string(r[f : l+1]), nil
	case "equal", "compare":
		nocase := false
		length := -1
		for len(a) > 2 && strings.HasPrefix(a[0], "-") {
			switch a[0] {
			case "-nocase":
				nocase = true
				a = a[1:]
			case "-length":
				n, err := strconv.Atoi(a[1])
				if err != nil {
					return "", errorf("expected integer but got %q", a[1])
				}
				length = n
				a = a[2:]
			default:
				return "", errorf("bad option %q: must be -nocase or -length", a[0])
			}
		}
		if len(a) != 2 {
			return "", wrongArgs("string " + sub + " ?-nocase? ?-length int? string1 string2")
		}
		x, y := a[0], a[1]
		if length >= 0 {
			x, y = firstRunes(x, length), firstRunes(y, length)
		}
		if nocase {
			x, y = strings.ToLower(x), strings.ToLower(y)
		}
		if sub == "equal" {
			return boolStr(x == y), nil
		}
		return strconv.Itoa(strings.Compare(x, y)), nil
	case "match":
		nocase := false
		if len(a) == 3 && a[0] == "-nocase" {
			nocase, a = true, a[1:]
		}
		if len(a) != 2 {
			return "", wrongArgs("string match ?-nocase? pattern string")
		}
		return boolStr(globMatch(a[0], a[1], nocase)), nil
	case "map":
		nocase := false
		if len(a) == 3 && a[0] == "-nocase" {
			nocase, a = true, a[1:]
		}
		if len(a) != 2 {
			return "", wrongArgs("string map ?-nocase? mapping string")
		}
		m, err := SplitList(a[0])
		if err != nil {
			return "", err
		}
		if len(m)%2 != 0 {
			return "", errorf("char map list unbalanced")
		}
		return stringMap(m, a[1], nocase), nil
	case "tolower", "toupper", "totitle":
		if len(a) < 1 || len(a) > 3 {
			return "", wrongArgs("string " + sub + " string ?first? ?last?")
		}
		r := []rune(a[0])
		f, l := 0, len(r)-1
		var err error
		if len(a) > 1 {
			if f, err = parseIndex(a[1], len(r)); err != nil {
				return "", err
			}
			l = f
		}
		if len(a) > 2 {
			if l, err = parseIndex(a[2], len(r)); err != nil {
				return "", err
			}
		}
		for i := range r {
			if i < f || i > l {
				continue
			}
			switch {
			case sub == "tolower":
				r[i] = unicode.ToLower(r[i])
			case sub == "toupper" || i == f:
				r[i] = unicode.ToUpper(r[i])
			default:
				r[i] = unicode.ToLower(r[i])
			}
		}
		return string(r), nil
	case "trim", "trimleft", "trimright":
		if err := need(1, 2, "string ?chars?"); err != nil {
			return "", err
		}
		chars := " \t\n\r\v\f"
		if len(a) == 2 {
			chars = a[1]
		}
		switch sub {
		case "trim":
			return strings.Trim(a[0], chars), nil
		case "trimleft":
			return strings.TrimLeft(a[0], chars), nil
		}
		return strings.TrimRight(a[0], chars), nil
	case "first", "last":
		if err := need(2, 3, "needleString haystackString ?startIndex?"); err != nil {
			return "", err
		}
		hay := []rune(a[1])
		needle := []rune(a[0])
		if sub == "first" {
			start := 0
			if len(a) == 3 {
				var err error
				if start, err = parseIndex(a[2], len(hay)); err != nil {
					return "", err
				}
				if start < 0 {
					start = 0
				}
			}
			for i := start; i+len(needle) <= len(hay); i++ {
				if string(hay[i:i+len(needle)]) == string(needle) {
					return strconv.Itoa(i), nil
				}
			}
			return "-1", nil
		}
		end := len(hay) - len(needle)
		if len(a) == 3 {
			e, err := parseIndex(a[2], len(hay))
			if err != nil {
				return "", err
			}
			if e < end+0 {
				end = e - len(needle) + 1
			}
		}
		for i := end; i >= 0; i-- {
			if i+len(needle) <= len(hay) && string(hay[i:i+len(needle)]) == string(needle) {
				return strconv.Itoa(i), nil
			}
		}
		return "-1", nil
	case "repeat":
		if err := need(2, 2, "string count"); err != nil {
			return "", err
		}
		n, err := strconv.Atoi(a[1])
		if err != nil {
			return "", errorf("expected integer but got %q", a[1])
		}
		if n < 0 || n*len(a[0]) > 1<<26 {
			return "", errorf("string size overflow")
		}
		return strings.Repeat(a[0], n), nil
	case "reverse":
		if err := need(1, 1, "string"); err != nil {
			return "", err
		}
		r := []rune(a[0])
		for i, j := 0, len(r)-1; i < j; i, j = i+1, j-1 {
			r[i], r[j] = r[j], r[i]
		}
		return string(r), nil
	case "replace":
		if err := need(3, 4, "string first last ?string?"); err != nil {
			return "", err
		}
		r := []rune(a[0])
		f, err := parseIndex(a[1], len(r))
		if err != nil {
			return "", err
		}
		l, err := parseIndex(a[2], len(r))
		if err != nil {
			return "", err
		}
		if f < 0 {
			f = 0
		}
		if l >= len(r) {
			l = len(r) - 1
		}
		if f > l || f >= len(r) {
			return a[0], nil
		}
		repl := ""
		if len(a) == 4 {
			repl = a[3]
		}
		return string(r[:f]) + repl + string(r[l+1:]), nil
	case "insert":
		if err := need(3, 3, "string index insertString"); err != nil {
			return "", err
		}
		r := []rune(a[0])
		i, err := parseIndex(a[1], len(r))
		if err != nil {
			return "", err
		}
		if a[1] == "end" {
			i = len(r)
		}
		if i < 0 {
			i = 0
		}
		if i > len(r) {
			i = len(r)
		}
		return string(r[:i]) + a[2] + string(r[i:]), nil
	case "wordstart", "wordend":
		if err := need(2, 2, "string charIndex"); err != nil {
			return "", err
		}
		r := []rune(a[0])
		i, err := parseIndex(a[1], len(r))
		if err != nil {
			return "", err
		}
		if i < 0 {
			i = 0
		}
		if i >= len(r) {
			if sub == "wordend" {
				return strconv.Itoa(len(r)), nil
			}
			i = len(r) - 1
		}
		word := func(c rune) bool { return unicode.IsLetter(c) || unicode.IsDigit(c) || c == '_' }
		if sub == "wordstart" {
			if len(r) == 0 {
				return "0", nil
			}
			if !word(r[i]) {
				return strconv.Itoa(i), nil
			}
			for i > 0 && word(r[i-1]) {
				i--
			}
			return strconv.Itoa(i), nil
		}
		if !word(r[i]) {
			return strconv.Itoa(i + 1), nil
		}
		for i < len(r) && word(r[i]) {
			i++
		}
		return strconv.Itoa(i), nil
	case "cat":
		return strings.Join(a, ""), nil
	case "is":
		return in.stringIs(a)
	}
	return "", errorf("unknown or ambiguous subcommand %q: must be cat, compare, equal, first, index, insert, is, last, length, map, match, range, repeat, replace, reverse, tolower, totitle, toupper, trim, trimleft, trimright, wordend, or wordstart", sub)
}

func firstRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	i := 0
	for count := 0; count < n && i < len(s); count++ {
		_, w := utf8.DecodeRuneInString(s[i:])
		i += w
	}
	return s[:i]
}

// stringMap implements "string map": at each position the first matching key
// is replaced, and replaced text is not scanned again.
func stringMap(m []string, s string, nocase bool) string {
	var sb strings.Builder
	i := 0
	cmp := s
	if nocase {
		cmp = strings.ToLower(s)
	}
outer:
	for i < len(s) {
		for k := 0; k < len(m); k += 2 {
			key := m[k]
			if key == "" {
				continue
			}
			if nocase {
				key = strings.ToLower(key)
			}
			if strings.HasPrefix(cmp[i:], key) {
				sb.WriteString(m[k+1])
				i += len(key)
				continue outer
			}
		}
		_, w := utf8.DecodeRuneInString(s[i:])
		sb.WriteString(s[i : i+w])
		i += w
	}
	return sb.String()
}

var isClasses = []string{"alnum", "alpha", "ascii", "control", "boolean", "dict", "digit", "double", "entier", "false",
	"graph", "integer", "list", "lower", "print", "punct", "space", "true", "upper", "wideinteger", "wordchar", "xdigit"}

func isPunctRune(r rune) bool {
	return unicode.In(r, unicode.Pc, unicode.Pd, unicode.Ps, unicode.Pe, unicode.Pi, unicode.Pf, unicode.Po)
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.Is(unicode.Nd, r) || unicode.Is(unicode.Pc, r)
}

func isGraphRune(r rune) bool {
	return isWordRune(r) || isPunctRune(r) ||
		unicode.In(r, unicode.Mn, unicode.Me, unicode.Mc, unicode.Nl, unicode.No, unicode.Sm, unicode.Sc, unicode.Sk, unicode.So)
}

func isUniSpace(r rune) bool {
	if r < 0x80 {
		return isTclSpace(byte(r))
	}
	switch r {
	case 0x85, 0x180E, 0x200B, 0x202F, 0x2060, 0xFEFF:
		return true
	}
	return unicode.In(r, unicode.Zs, unicode.Zl, unicode.Zp)
}

// numberStop is how far into s a number reads, as TclParseNumber's stop
// pointer: the longest prefix that is a number, or 0.
func numberStop(s string, intOnly bool) int {
	for k := len(s); k > 0; k-- {
		if n, ok := parseNumber(s[:k]); ok && (!intOnly || n.isInt()) {
			return k
		}
	}
	return 0
}

func (in *Interp) stringIs(a []string) (string, error) {
	usage := "string is class ?-strict? ?-failindex var? str"
	if len(a) < 2 || len(a) > 5 {
		return "", wrongArgs(usage)
	}
	class, err := matchWord(a[0], isClasses, "class", true)
	if err != nil {
		return "", err
	}
	strict, failVar, hasFail := false, "", false
	opts := a[1 : len(a)-1]
	for i := 0; i < len(opts); i++ {
		o, err := matchWord(opts[i], []string{"-strict", "-failindex"}, "option", true)
		if err != nil {
			return "", err
		}
		if o == "-strict" {
			strict = true
			continue
		}
		if i+1 >= len(opts) {
			return "", wrongArgs("string is " + a[0] + " ?-strict? ?-failindex var? str")
		}
		i++
		failVar, hasFail = opts[i], true
	}
	s := a[len(a)-1]
	result, failat := true, 0
	var chcomp func(rune) bool
	switch class {
	case "alnum":
		chcomp = func(r rune) bool { return unicode.IsLetter(r) || unicode.Is(unicode.Nd, r) }
	case "alpha":
		chcomp = unicode.IsLetter
	case "ascii":
		chcomp = func(r rune) bool { return r < 128 }
	case "control":
		chcomp = func(r rune) bool { return unicode.In(r, unicode.Cc, unicode.Cf) }
	case "digit":
		chcomp = func(r rune) bool { return unicode.Is(unicode.Nd, r) }
	case "graph":
		chcomp = isGraphRune
	case "lower":
		chcomp = func(r rune) bool { return unicode.Is(unicode.Ll, r) }
	case "print":
		chcomp = func(r rune) bool {
			return isGraphRune(r) || unicode.In(r, unicode.Zs, unicode.Zl, unicode.Zp)
		}
	case "punct":
		chcomp = isPunctRune
	case "space":
		chcomp = isUniSpace
	case "upper":
		chcomp = func(r rune) bool { return unicode.Is(unicode.Lu, r) }
	case "wordchar":
		chcomp = isWordRune
	case "xdigit":
		chcomp = func(r rune) bool { return r < 128 && hexVal(byte(r)) >= 0 }
	case "boolean", "true", "false":
		b, ok := parseBool(s)
		switch {
		case !ok:
			result = !strict && s == ""
		case b:
			result = class != "false"
		default:
			result = class != "true"
		}
	case "dict", "list":
		l, err := SplitList(s)
		ok := err == nil
		if class == "dict" {
			ok = ok && len(l)%2 == 0
		}
		result = ok
		if !ok && hasFail {
			failat = listFailIndex(s)
		}
	case "double":
		if s == "" {
			result = !strict
			break
		}
		if _, ok := parseNumber(s); !ok {
			result = false
			failat = numberStop(s, false)
			if failat > 0 {
				failat = utf8.RuneCountInString(s[:failat])
			}
		}
	case "integer", "entier":
		if s == "" {
			result = !strict
			break
		}
		if n, ok := parseNumber(s); !ok || !n.isInt() {
			result = false
			failat = utf8.RuneCountInString(s[:numberStop(s, true)])
		}
	case "wideinteger":
		if s == "" {
			result = !strict
			break
		}
		if n, ok := parseNumber(s); !ok || !n.isInt() || !n.big().IsInt64() {
			result = false
			failat = -1
			if n, ok := parseNumber(s); !ok || !n.isInt() {
				failat = utf8.RuneCountInString(s[:numberStop(s, true)])
			}
		}
	}
	if chcomp != nil {
		if s == "" {
			result = !strict
		} else {
			for _, r := range s {
				if !chcomp(r) {
					result = false
					break
				}
				failat++
			}
		}
	}
	if !result && hasFail {
		if err := in.SetVar(failVar, strconv.Itoa(failat)); err != nil {
			return "", err
		}
	}
	return boolStr(result), nil
}

// listFailIndex is the character index where s stops being a list.
func listFailIndex(s string) int {
	p := 0
	for {
		for p < len(s) && isTclSpace(s[p]) {
			p++
		}
		if p >= len(s) {
			return -1
		}
		end := -1
		for q := p + 1; q <= len(s); q++ {
			if q < len(s) && !isTclSpace(s[q]) {
				continue
			}
			if l, err := SplitList(s[p:q]); err == nil && len(l) == 1 {
				end = q
				break
			}
		}
		if end < 0 {
			return utf8.RuneCountInString(s[:p])
		}
		p = end
	}
}

func hexVal(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}
