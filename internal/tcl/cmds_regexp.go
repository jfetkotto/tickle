package tcl

import (
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/jfetkotto/upfparse/internal/tcl/parse"
)

// Regular expressions use Go's RE2 engine. Tcl's ARE syntax is translated
// where the two differ (word boundaries, \u escapes, character class
// anchors). Constructs RE2 cannot express, such as back references and
// look-ahead, fail to compile and are reported as Tcl's "cannot compile
// regular expression" error.

var reCache sync.Map // key string -> *regexp.Regexp

type reFlags struct {
	nocase, line, linestop, lineanchor, expanded bool
}

func (f reFlags) key(pat string) string {
	b := []byte{'0', '0', '0', '0', '0'}
	for i, on := range []bool{f.nocase, f.line, f.linestop, f.lineanchor, f.expanded} {
		if on {
			b[i] = '1'
		}
	}
	return string(b) + pat
}

func compileRegexp(pat string, nocase bool) (*regexp.Regexp, error) {
	return compileFlags(pat, reFlags{nocase: nocase})
}

func compileFlags(pat string, f reFlags) (*regexp.Regexp, error) {
	key := f.key(pat)
	if r, ok := reCache.Load(key); ok {
		return r.(*regexp.Regexp), nil
	}
	src := translateRE(pat, f.expanded)
	flags := ""
	if f.nocase {
		flags += "i"
	}
	// By default "." matches a newline in Tcl; -line and -linestop change that.
	if !f.line && !f.linestop {
		flags += "s"
	}
	if f.line || f.lineanchor {
		flags += "m"
	}
	if flags != "" {
		src = "(?" + flags + ")" + src
	}
	re, err := regexp.Compile(src)
	if err != nil {
		return nil, errorf("cannot compile regular expression pattern: %s", strings.TrimPrefix(err.Error(), "error parsing regexp: "))
	}
	reCache.Store(key, re)
	return re, nil
}

// translateRE rewrites the parts of Tcl ARE syntax that RE2 spells differently.
func translateRE(p string, expanded bool) string {
	var sb strings.Builder
	inClass := false
	for i := 0; i < len(p); i++ {
		c := p[i]
		switch {
		case c == '\\' && i+1 < len(p):
			i++
			n := p[i]
			switch n {
			case 'm', 'M', 'y':
				if inClass {
					sb.WriteByte(n)
				} else {
					sb.WriteString(`\b`)
				}
			case 'Y':
				sb.WriteString(`\B`)
			case 'Z':
				sb.WriteString(`\z`)
			case 'u':
				j := i + 1
				for j < len(p) && j < i+5 && hexVal(p[j]) >= 0 {
					j++
				}
				sb.WriteString(`\x{` + p[i+1:j] + `}`)
				i = j - 1
			case 'U':
				j := i + 1
				for j < len(p) && j < i+9 && hexVal(p[j]) >= 0 {
					j++
				}
				sb.WriteString(`\x{` + p[i+1:j] + `}`)
				i = j - 1
			case 'x':
				j := i + 1
				for j < len(p) && hexVal(p[j]) >= 0 {
					j++
				}
				sb.WriteString(`\x{` + p[i+1:j] + `}`)
				i = j - 1
			default:
				sb.WriteByte('\\')
				sb.WriteByte(n)
			}
		case c == '[' && !inClass:
			if strings.HasPrefix(p[i:], "[[:<:]]") || strings.HasPrefix(p[i:], "[[:>:]]") {
				sb.WriteString(`\b`)
				i += 6
				continue
			}
			inClass = true
			sb.WriteByte(c)
			if i+1 < len(p) && p[i+1] == '^' {
				sb.WriteByte('^')
				i++
			}
			if i+1 < len(p) && p[i+1] == ']' {
				sb.WriteString(`\]`)
				i++
			}
		case c == ']' && inClass:
			inClass = false
			sb.WriteByte(c)
		case c == '[' && inClass && strings.HasPrefix(p[i:], "[:"):
			if j := strings.Index(p[i:], ":]"); j > 0 {
				sb.WriteString(p[i : i+j+2])
				i += j + 1
				continue
			}
			sb.WriteString(`\[`)
		case c == '[' && inClass:
			sb.WriteString(`\[`)
		case expanded && !inClass && (c == ' ' || c == '\t' || c == '\n' || c == '\r'):
		case expanded && !inClass && c == '#':
			for i < len(p) && p[i] != '\n' {
				i++
			}
		default:
			sb.WriteByte(c)
		}
	}
	return sb.String()
}

func registerRegexp(in *Interp) {
	in.Register("regexp", cmdRegexp)
	in.Register("regsub", cmdRegsub)
	in.Register("switch", cmdSwitch)
}

// runeIndex converts a byte offset in s to a character index.
func runeIndex(s string, off int) int { return utf8.RuneCountInString(s[:off]) }

func cmdRegexp(in *Interp, c *Call) (string, error) {
	args := c.Args[1:]
	var f reFlags
	all, inline, indices, about := false, false, false, false
	start := 0
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		sw := args[0]
		args = args[1:]
		if sw == "--" {
			break
		}
		switch sw {
		case "-all":
			all = true
		case "-inline":
			inline = true
		case "-indices":
			indices = true
		case "-nocase":
			f.nocase = true
		case "-line":
			f.line = true
		case "-linestop":
			f.linestop = true
		case "-lineanchor":
			f.lineanchor = true
		case "-expanded":
			f.expanded = true
		case "-about":
			about = true
		case "-start":
			if len(args) < 1 {
				return "", wrongArgs("regexp ?-option ...? exp string ?matchVar? ?subMatchVar ...?")
			}
			n, err := strconv.Atoi(args[0])
			if err != nil {
				return "", errorf("expected integer but got %q", args[0])
			}
			start, args = n, args[1:]
		default:
			return "", errorf("bad option %q: must be -all, -about, -indices, -inline, -expanded, -line, -linestop, -lineanchor, -nocase, -start, or --", sw)
		}
	}
	if len(args) < 2 {
		return "", wrongArgs("regexp ?-option ...? exp string ?matchVar? ?subMatchVar ...?")
	}
	re, err := compileFlags(args[0], f)
	if err != nil {
		return "", err
	}
	if about {
		return JoinList([]string{strconv.Itoa(re.NumSubexp()), ""}), nil
	}
	s, vars := args[1], args[2:]
	if inline && len(vars) > 0 {
		return "", errorf("regexp match variables not allowed when using -inline")
	}
	byteStart := 0
	if start > 0 {
		r := []rune(s)
		if start > len(r) {
			start = len(r)
		}
		byteStart = len(string(r[:start]))
	}
	var matches [][]int
	if all {
		matches = re.FindAllStringSubmatchIndex(s[byteStart:], -1)
	} else if m := re.FindStringSubmatchIndex(s[byteStart:]); m != nil {
		matches = [][]int{m}
	}
	for _, m := range matches {
		for k := range m {
			if m[k] >= 0 {
				m[k] += byteStart
			}
		}
	}
	element := func(m []int, g int) string {
		if m[2*g] < 0 {
			if indices {
				return "-1 -1"
			}
			return ""
		}
		if indices {
			return strconv.Itoa(runeIndex(s, m[2*g])) + " " + strconv.Itoa(runeIndex(s, m[2*g+1])-1)
		}
		return s[m[2*g]:m[2*g+1]]
	}
	if inline {
		var out []string
		for _, m := range matches {
			for g := 0; g <= re.NumSubexp(); g++ {
				out = append(out, element(m, g))
			}
		}
		return JoinList(out), nil
	}
	if len(matches) == 0 {
		for _, v := range vars {
			if err := in.SetVar(v, ""); err != nil {
				return "", err
			}
		}
		return "0", nil
	}
	last := matches[len(matches)-1]
	for i, v := range vars {
		val := ""
		if i <= re.NumSubexp() {
			val = element(last, i)
		}
		if err := in.SetVar(v, val); err != nil {
			return "", err
		}
	}
	if all {
		return strconv.Itoa(len(matches)), nil
	}
	return "1", nil
}

func cmdRegsub(in *Interp, c *Call) (string, error) {
	args := c.Args[1:]
	var f reFlags
	all := false
	start := 0
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		sw := args[0]
		args = args[1:]
		if sw == "--" {
			break
		}
		switch sw {
		case "-all":
			all = true
		case "-nocase":
			f.nocase = true
		case "-line":
			f.line = true
		case "-linestop":
			f.linestop = true
		case "-lineanchor":
			f.lineanchor = true
		case "-expanded":
			f.expanded = true
		case "-start":
			if len(args) < 1 {
				return "", wrongArgs("regsub ?-option ...? exp string subSpec ?varName?")
			}
			n, err := strconv.Atoi(args[0])
			if err != nil {
				return "", errorf("expected integer but got %q", args[0])
			}
			start, args = n, args[1:]
		default:
			return "", errorf("bad option %q: must be -all, -command, -expanded, -line, -linestop, -lineanchor, -nocase, -start, or --", sw)
		}
	}
	if len(args) < 3 || len(args) > 4 {
		return "", wrongArgs("regsub ?-option ...? exp string subSpec ?varName?")
	}
	re, err := compileFlags(args[0], f)
	if err != nil {
		return "", err
	}
	s, spec := args[1], args[2]
	byteStart := 0
	if start > 0 {
		r := []rune(s)
		if start > len(r) {
			start = len(r)
		}
		byteStart = len(string(r[:start]))
	}
	var ms [][]int
	if all {
		ms = re.FindAllStringSubmatchIndex(s[byteStart:], -1)
	} else if m := re.FindStringSubmatchIndex(s[byteStart:]); m != nil {
		ms = [][]int{m}
	}
	var sb strings.Builder
	sb.WriteString(s[:byteStart])
	pos := byteStart
	for _, m := range ms {
		for k := range m {
			if m[k] >= 0 {
				m[k] += byteStart
			}
		}
		sb.WriteString(s[pos:m[0]])
		sb.WriteString(expandSub(spec, s, m))
		pos = m[1]
	}
	sb.WriteString(s[pos:])
	if len(args) == 4 {
		if err := in.SetVar(args[3], sb.String()); err != nil {
			return "", err
		}
		return strconv.Itoa(len(ms)), nil
	}
	return sb.String(), nil
}

// expandSub builds the replacement text: & and \0 are the whole match, \1 to
// \9 are groups, and \& and \\ are literal.
func expandSub(spec, s string, m []int) string {
	var sb strings.Builder
	group := func(g int) {
		if 2*g+1 < len(m) && m[2*g] >= 0 {
			sb.WriteString(s[m[2*g]:m[2*g+1]])
		}
	}
	for i := 0; i < len(spec); i++ {
		switch c := spec[i]; {
		case c == '&':
			group(0)
		case c == '\\' && i+1 < len(spec):
			i++
			if d := spec[i]; d >= '0' && d <= '9' {
				group(int(d - '0'))
			} else {
				sb.WriteByte(d)
			}
		default:
			sb.WriteByte(c)
		}
	}
	return sb.String()
}

var switchOpts = []string{"-exact", "-glob", "-indexvar", "-integer", "-matchvar", "-nocase", "-regexp", "--"}

func switchErr(msg string, code ...string) error {
	e := errorf("%s", msg)
	e.ErrorCode = "TCL OPERATION SWITCH " + strings.Join(code, " ")
	return e
}

func cmdSwitch(in *Interp, c *Call) (string, error) {
	n := len(c.Args)
	mode := "-exact"
	found := false
	nocase := false
	matchVar, indexVar := "", ""
	hasMatch, hasIndex := false, false
	i := 1
	for ; i < n-2; i++ {
		if !strings.HasPrefix(c.Args[i], "-") {
			break
		}
		opt, err := matchWord(c.Args[i], switchOpts, "option", true)
		if err != nil {
			return "", err
		}
		done := false
		switch opt {
		case "--":
			i++
			done = true
		case "-nocase":
			nocase = true
		case "-indexvar":
			i++
			if i >= n-2 {
				return "", switchErr("missing variable name argument to -indexvar option", "NOVAR")
			}
			indexVar, hasIndex = c.Args[i], true
		case "-matchvar":
			i++
			if i+2 >= n {
				return "", switchErr("missing variable name argument to -matchvar option", "NOVAR")
			}
			matchVar, hasMatch = c.Args[i], true
		default:
			if found {
				return "", switchErr(fmt.Sprintf("bad option %q: %s option already found", c.Args[i], mode), "DOUBLEOPT")
			}
			found, mode = true, opt
		}
		if done {
			break
		}
	}
	if n < i+2 {
		return "", wrongArgs("switch ?-option ...? string ?pattern body ...? ?default body?")
	}
	if mode == "-integer" && nocase {
		return "", switchErr("-nocase option cannot be used with -integer option", "MODERESTRICTION")
	}
	if hasIndex && mode != "-regexp" {
		return "", switchErr("-indexvar option requires -regexp option", "MODERESTRICTION")
	}
	if hasMatch && mode != "-regexp" {
		return "", switchErr("-matchvar option requires -regexp option", "MODERESTRICTION")
	}
	subject := c.Args[i]
	rest := c.Args[i+1:]
	bodyBase := i + 1 // index in c.Args of rest[0]
	var armWords []*parse.Word
	split := false
	if len(rest) == 1 {
		l, err := SplitList(rest[0])
		if err != nil {
			return "", err
		}
		if len(l) < 1 {
			return "", wrongArgs("switch ?-option ...? string {?pattern body ...? ?default body?}")
		}
		rest, bodyBase, split = l, -1, true
		// A literal list is also a script of one command, whose words are
		// the arms, so their positions are known.
		if w := c.Word(n - 1); w != nil && w.Kind == parse.Braced {
			if ls, ds := parse.ParseAtConts(in.file, c.Args[n-1], w.InnerPos.Line, w.InnerPos.Character, w.Conts); len(ds) == 0 && len(ls.Commands) == 1 && len(ls.Commands[0].Words) == len(l) {
				armWords = ls.Commands[0].Words
			}
		}
	}
	if len(rest)%2 != 0 {
		msg := "extra switch pattern with no body"
		code := []string{"BADARM"}
		if split {
			for k := 0; k < len(rest); k += 2 {
				if strings.HasPrefix(rest[k], "#") {
					msg += ", this may be due to a comment incorrectly placed outside of a switch body - see the \"switch\" documentation"
					code = append(code, "COMMENT?")
					break
				}
			}
		}
		return "", switchErr(msg, code...)
	}
	if rest[len(rest)-1] == "-" {
		return "", switchErr(fmt.Sprintf("no body specified for pattern %q", rest[len(rest)-2]), "BADARM", "FALLTHROUGH")
	}
	var subjInt *big.Int
	if mode == "-integer" {
		v, ok := parseNumber(subject)
		if !ok || !v.isInt() {
			return "", expectedInt(subject)
		}
		subjInt = v.big()
	}
	for i := 0; i < len(rest); i += 2 {
		pat := rest[i]
		matched := false
		var m []int
		last := i == len(rest)-2
		switch {
		case last && pat == "default":
			matched = true
			if hasIndex {
				if err := in.SetVar(indexVar, ""); err != nil {
					return "", err
				}
			}
			if hasMatch {
				if err := in.SetVar(matchVar, ""); err != nil {
					return "", err
				}
			}
		case mode == "-exact":
			if nocase {
				matched = strings.EqualFold(subject, pat)
			} else {
				matched = subject == pat
			}
		case mode == "-glob":
			matched = globMatch(pat, subject, nocase)
		case mode == "-integer":
			v, ok := parseNumber(pat)
			if !ok || !v.isInt() {
				return "", expectedInt(pat)
			}
			matched = v.big().Cmp(subjInt) == 0
		default:
			re, err := compileFlags(pat, reFlags{nocase: nocase})
			if err != nil {
				return "", err
			}
			m = re.FindStringSubmatchIndex(subject)
			matched = m != nil
		}
		if !matched {
			continue
		}
		if m != nil && (hasMatch || hasIndex) {
			var vals, idx []string
			for g := 0; 2*g < len(m); g++ {
				end := -1
				if m[2*g] >= 0 {
					end = runeIndex(subject, m[2*g+1])
				}
				if end <= 0 {
					vals = append(vals, "")
					idx = append(idx, "-1 -1")
					continue
				}
				vals = append(vals, subject[m[2*g]:m[2*g+1]])
				idx = append(idx, strconv.Itoa(runeIndex(subject, m[2*g]))+" "+strconv.Itoa(end-1))
			}
			if hasIndex {
				var il []string
				for _, x := range idx {
					il = append(il, "{"+x+"}")
				}
				if err := in.SetVar(indexVar, strings.Join(il, " ")); err != nil {
					return "", err
				}
			}
			if hasMatch {
				if err := in.SetVar(matchVar, JoinList(vals)); err != nil {
					return "", err
				}
			}
		}
		j := i + 1
		for rest[j] == "-" {
			j += 2
			if j >= len(rest) {
				return "", errorf("no body specified for pattern %q", rest[j-2])
			}
		}
		var res string
		var err error
		if bodyBase >= 0 {
			res, err = in.evalBody(c, bodyBase+j)
		} else if armWords != nil {
			res, err = in.evalWordBody(armWords[j], rest[j], false)
		} else {
			res, err = in.Eval(rest[j])
		}
		if e, ok := err.(*Exception); ok && e.Code == CodeError {
			addContext(err, "%q arm line %d", rest[i], e.Line)
		}
		return res, err
	}
	return "", nil
}
