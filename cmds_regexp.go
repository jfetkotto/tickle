package tickle

import (
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/jfetkotto/tickle/internal/tclre"
	"github.com/jfetkotto/tickle/parse"
)

var reCache sync.Map // key string -> *tclre.Regexp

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

// reProg adds string matching to a compiled expression.
type reProg struct{ *tclre.Regexp }

func (p reProg) MatchString(s string) bool { return p.Find([]rune(s), 0, 0) != nil }

func compileRegexp(pat string, nocase bool) (reProg, error) {
	return compileFlags(pat, reFlags{nocase: nocase})
}

func compileFlags(pat string, f reFlags) (reProg, error) {
	key := f.key(pat)
	if r, ok := reCache.Load(key); ok {
		return reProg{r.(*tclre.Regexp)}, nil
	}
	re, err := tclre.Compile(pat, tclre.Flags{
		NoCase:     f.nocase,
		LineStop:   f.line || f.linestop,
		LineAnchor: f.line || f.lineanchor,
		Expanded:   f.expanded,
	})
	if err != nil {
		e := errorf("couldn't compile regular expression pattern: %s", err.Error())
		e.ErrorCode = "REGEXP COMPILE"
		return reProg{}, e
	}
	reCache.Store(key, re)
	return reProg{re}, nil
}

func registerRegexp(in *Interp) {
	in.Register("regexp", cmdRegexp)
	in.Register("regsub", cmdRegsub)
	in.Register("switch", cmdSwitch)
}

// runeIndex converts a byte offset in s to a character index.
func runeIndex(s string, off int) int { return utf8.RuneCountInString(s[:off]) }

var regexpOpts = []string{"-all", "-about", "-indices", "-inline", "-expanded", "-line", "-linestop", "-lineanchor", "-nocase", "-start", "--"}
var regsubOpts = []string{"-all", "-nocase", "-expanded", "-line", "-linestop", "-lineanchor", "-start", "--"}

// reOptions reads the leading options of regexp or regsub.
func reOptions(args []string, names []string, usage string) (opts map[string]bool, f reFlags, start, cmdArg string, rest []string, err error) {
	opts = map[string]bool{}
	start = "0"
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		// Tcl 8.6 takes these options exactly, except that -nocase may be
		// abbreviated.
		sw := args[0]
		if len(sw) >= 2 && strings.HasPrefix("-nocase", sw) && slices.Contains(names, "-about") {
			sw = "-nocase"
		}
		if !slices.Contains(names, sw) {
			e := errorf("bad option %q: must be %s", args[0], joinOr(names))
			e.ErrorCode = "TCL LOOKUP INDEX option"
			return nil, f, "", "", nil, e
		}
		args = args[1:]
		switch sw {
		case "--":
			return opts, f, start, cmdArg, args, nil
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
				return nil, f, "", "", nil, wrongArgs(usage)
			}
			if _, e := parseIndex(args[0], 1<<30); e != nil {
				return nil, f, "", "", nil, e
			}
			start, args = args[0], args[1:]
		case "-command":
			opts[sw] = true
		default:
			opts[sw] = true
		}
	}
	return opts, f, start, cmdArg, args, nil
}

func startOffset(spec string, n int) (int, bool, error) {
	i, err := parseIndex(spec, n+1)
	if err != nil {
		return 0, false, err
	}
	if i < 0 {
		i = 0
	}
	return i, i > n, nil
}

func cmdRegexp(in *Interp, c *Call) (string, error) {
	const usage = "regexp ?-option ...? exp string ?matchVar? ?subMatchVar ...?"
	opts, f, startSpec, _, args, err := reOptions(c.Args[1:], regexpOpts, usage)
	if err != nil {
		return "", err
	}
	all, inline, indices, about := opts["-all"], opts["-inline"], opts["-indices"], opts["-about"]
	if about {
		if len(args) < 1 {
			return "", wrongArgs(usage)
		}
	} else if len(args) < 2 {
		return "", wrongArgs(usage)
	}
	re, err := compileFlags(args[0], f)
	if err != nil {
		return "", err
	}
	if about {
		return JoinList([]string{strconv.Itoa(re.NumSubexp()), JoinList(re.InfoFlags())}), nil
	}
	s, vars := args[1], args[2:]
	if inline && len(vars) > 0 {
		return "", errorf("regexp match variables not allowed when using -inline")
	}
	rs := []rune(s)
	start, past, err := startOffset(startSpec, len(rs))
	if err != nil {
		return "", err
	}
	var matches [][]int
	if !past {
		if all {
			matches = re.FindAll(rs, start)
		} else if m := re.Find(rs, start, start); m != nil {
			matches = [][]int{m}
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
			return strconv.Itoa(m[2*g]) + " " + strconv.Itoa(m[2*g+1]-1)
		}
		return string(rs[m[2*g]:m[2*g+1]])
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
		return "0", nil
	}
	last := matches[len(matches)-1]
	for i, v := range vars {
		val := ""
		if indices {
			val = "-1 -1"
		}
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
	const usage = "regsub ?-option ...? exp string subSpec ?varName?"
	opts, f, startSpec, _, args, err := reOptions(c.Args[1:], regsubOpts, usage)
	if err != nil {
		return "", err
	}
	if len(args) < 3 || len(args) > 4 {
		return "", wrongArgs(usage)
	}
	var cmdPrefix []string
	if opts["-command"] {
		cmdPrefix, err = SplitList(args[2])
		if err != nil {
			return "", err
		}
		if len(cmdPrefix) == 0 {
			return "", errorf("command prefix must be a list of at least one element")
		}
	}
	re, err := compileFlags(args[0], f)
	if err != nil {
		return "", err
	}
	s, spec := args[1], args[2]
	rs := []rune(s)
	start, past, err := startOffset(startSpec, len(rs))
	if err != nil {
		return "", err
	}
	var ms [][]int
	if !past {
		if opts["-all"] {
			ms = re.FindAll(rs, start)
			// The literally empty pattern does not match at the end.
			if n := len(ms); args[0] == "" && n > 0 && ms[n-1][0] == len(rs) && ms[n-1][1] == len(rs) {
				ms = ms[:n-1]
			}
		} else if m := re.Find(rs, start, start); m != nil {
			ms = [][]int{m}
		}
	}
	var sb strings.Builder
	sb.WriteString(string(rs[:min(start, len(rs))]))
	pos := min(start, len(rs))
	for _, m := range ms {
		sb.WriteString(string(rs[pos:m[0]]))
		if cmdPrefix != nil {
			words := append([]string(nil), cmdPrefix...)
			for g := 0; 2*g < len(m); g++ {
				if m[2*g] < 0 {
					words = append(words, "")
				} else {
					words = append(words, string(rs[m[2*g]:m[2*g+1]]))
				}
			}
			r, err := in.Eval(JoinList(words))
			if err != nil {
				return "", err
			}
			sb.WriteString(r)
		} else {
			sb.WriteString(expandSub(spec, rs, m))
		}
		pos = m[1]
	}
	sb.WriteString(string(rs[min(pos, len(rs)):]))
	if len(args) == 4 {
		if err := in.SetVar(args[3], sb.String()); err != nil {
			return "", err
		}
		return strconv.Itoa(len(ms)), nil
	}
	return sb.String(), nil
}

// expandSub builds the replacement text: & and \0 are the whole match, \1 to
// \9 are groups, and \& and \\ are literal. Any other backslash is kept.
func expandSub(spec string, rs []rune, m []int) string {
	var sb strings.Builder
	group := func(g int) {
		if 2*g+1 < len(m) && m[2*g] >= 0 {
			sb.WriteString(string(rs[m[2*g]:m[2*g+1]]))
		}
	}
	for i := 0; i < len(spec); i++ {
		switch c := spec[i]; {
		case c == '&':
			group(0)
		case c == '\\' && i+1 < len(spec):
			d := spec[i+1]
			switch {
			case d >= '0' && d <= '9':
				group(int(d - '0'))
				i++
			case d == '\\' || d == '&':
				sb.WriteByte(d)
				i++
			default:
				sb.WriteByte('\\')
			}
		default:
			sb.WriteByte(c)
		}
	}
	return sb.String()
}

var switchOpts = []string{"-exact", "-glob", "-indexvar", "-matchvar", "-nocase", "-regexp", "--"}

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
			if ws := parse.ParseListAt(in.file, c.Args[n-1], w.InnerPos.Line, w.InnerPos.Character, w.Conts); len(ws) == len(l) {
				armWords = ws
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
			rsub := []rune(subject)
			m = re.Find(rsub, 0, 0)
			matched = m != nil
			if matched {
				for g := range m {
					if m[g] >= 0 {
						m[g] = len(string(rsub[:m[g]]))
					}
				}
			}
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
