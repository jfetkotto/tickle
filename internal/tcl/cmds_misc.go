package tcl

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jfetkotto/upfparse/diag"
	"github.com/jfetkotto/upfparse/internal/tcl/parse"
)

func registerMisc(in *Interp) {
	for name, fn := range map[string]CmdFunc{
		"format": cmdFormat, "scan": cmdScan, "subst": cmdSubst, "try": cmdTry,
		"throw": cmdThrow, "apply": cmdApply, "interp": cmdInterp, "unknown": cmdUnknown, "file": cmdFile, "binary": cmdBinary, "fpclassify": cmdFpclassify,
		"tcl::build-info": func(in *Interp, c *Call) (string, error) {
			if len(c.Args) > 1 {
				return "0", nil
			}
			return "", nil
		},
	} {
		in.Register(name, fn)
	}
}

// ---- format ----

func cmdFormat(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgs("format formatString ?arg ...?")
	}
	return formatString(c.Args[1], c.Args[2:])
}

func formatString(f string, args []string) (string, error) {
	var sb strings.Builder
	next := 0
	positional := -1 // -1 unknown, 0 sequential, 1 XPG3 "%n$"
	for i := 0; i < len(f); i++ {
		if f[i] != '%' {
			sb.WriteByte(f[i])
			continue
		}
		i++
		if i >= len(f) {
			return "", errorf("format string ended in middle of field specifier")
		}
		if f[i] == '%' {
			sb.WriteByte('%')
			continue
		}
		spec := "%"
		argIdx := -1
		// optional "n$"
		if j := i; j < len(f) && f[j] >= '1' && f[j] <= '9' {
			for j < len(f) && f[j] >= '0' && f[j] <= '9' {
				j++
			}
			if j < len(f) && f[j] == '$' {
				n, _ := strconv.Atoi(f[i:j])
				argIdx = n - 1
				i = j + 1
				if positional == 0 {
					return "", errorf("cannot mix \"%%\" and \"%%n$\" conversion specifiers")
				}
				positional = 1
			}
		}
		if argIdx < 0 {
			if positional == 1 {
				return "", errorf("cannot mix \"%%\" and \"%%n$\" conversion specifiers")
			}
			positional = 0
		}
		for i < len(f) && strings.IndexByte("-+ 0#", f[i]) >= 0 {
			spec += string(f[i])
			i++
		}
		take := func() (string, error) {
			idx := argIdx
			if idx < 0 {
				idx = next
				next++
			}
			if idx >= len(args) {
				if argIdx >= 0 {
					return "", errorf("\"%%n$\" argument index out of range")
				}
				return "", errorf("not enough arguments for all format specifiers")
			}
			return args[idx], nil
		}
		if i < len(f) && f[i] == '*' {
			a, err := take()
			if err != nil {
				return "", err
			}
			n, ok := parseNumber(a)
			if !ok || !n.isInt() {
				return "", errorf("expected integer but got %q", a)
			}
			spec += n.String()
			i++
		} else {
			for i < len(f) && f[i] >= '0' && f[i] <= '9' {
				spec += string(f[i])
				i++
			}
		}
		hasPrec := false
		prec := -1
		if i < len(f) && f[i] == '.' {
			hasPrec = true
			i++
			ps := i
			if i < len(f) && f[i] == '*' {
				a, err := take()
				if err != nil {
					return "", err
				}
				n, ok := parseNumber(a)
				if !ok || !n.isInt() {
					return "", errorf("expected integer but got %q", a)
				}
				prec = int(n.big().Int64())
				i++
			} else {
				for i < len(f) && f[i] >= '0' && f[i] <= '9' {
					i++
				}
				prec, _ = strconv.Atoi(f[ps:i])
			}
		}
		for i < len(f) && (f[i] == 'h' || f[i] == 'l' || f[i] == 'L' || f[i] == 'q' || f[i] == 'j' || f[i] == 't' || f[i] == 'z') {
			i++
		}
		if i >= len(f) {
			return "", errorf("format string ended in middle of field specifier")
		}
		conv := f[i]
		if w := fieldWidth(spec); w > maxFormatWidth || prec > maxFormatWidth {
			return "", errorf("field width or precision too large")
		}
		if strings.IndexByte("diuoxXbcsfFeEgGaA", conv) < 0 {
			return "", errorf("bad field specifier %q", string(conv))
		}
		a, err := take()
		if err != nil {
			return "", err
		}
		out, err := formatOne(spec, conv, hasPrec, prec, a)
		if err != nil {
			return "", err
		}
		sb.WriteString(out)
	}
	return sb.String(), nil
}

func formatOne(spec string, conv byte, hasPrec bool, prec int, arg string) (string, error) {
	pr := ""
	if hasPrec && prec >= 0 {
		pr = "." + strconv.Itoa(prec)
	}
	switch conv {
	case 's':
		if hasPrec && prec >= 0 {
			arg = firstRunes(arg, prec)
		}
		return fmt.Sprintf(spec+"s", arg), nil
	case 'c':
		n, ok := parseNumber(arg)
		if !ok || !n.isInt() {
			return "", errorf("expected integer but got %q", arg)
		}
		return fmt.Sprintf(spec+"s", string(rune(n.big().Int64()))), nil
	case 'd', 'i', 'u', 'o', 'x', 'X', 'b':
		n, ok := parseNumber(arg)
		if !ok {
			return "", errorf("expected integer but got %q", arg)
		}
		if !n.isInt() {
			return "", errorf("expected integer but got %q", arg)
		}
		b := n.big()
		verb := string(conv)
		if conv == 'i' || conv == 'u' {
			verb = "d"
		}
		if b.Sign() < 0 && strings.IndexByte("uoxXb", conv) >= 0 && b.IsInt64() {
			// A negative number prints as unsigned in the width it fits, as in C.
			if v := b.Int64(); v >= math.MinInt32 {
				b = new(big.Int).SetUint64(uint64(uint32(v)))
			} else {
				b = new(big.Int).SetUint64(uint64(v))
			}
		}
		return fmt.Sprintf(spec+pr+verb, b), nil
	}
	n, ok := parseNumber(arg)
	if !ok {
		return "", errorf("expected floating-point number but got %q", arg)
	}
	f := n.float()
	switch {
	case math.IsInf(f, 1):
		return fmt.Sprintf(stripNumFlags(spec)+"s", "Inf"), nil
	case math.IsInf(f, -1):
		return fmt.Sprintf(stripNumFlags(spec)+"s", "-Inf"), nil
	case math.IsNaN(f):
		return fmt.Sprintf(stripNumFlags(spec)+"s", "NaN"), nil
	}
	if !hasPrec && conv != 'a' && conv != 'A' {
		pr = ".6"
	}
	return fmt.Sprintf(spec+pr+string(conv), f), nil
}

func stripNumFlags(spec string) string {
	return strings.ReplaceAll(strings.ReplaceAll(spec, "0", ""), "#", "")
}

// ---- scan ----

func cmdScan(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 3 {
		return "", wrongArgs("scan string format ?varName ...?")
	}
	vals, consumed, err := scanString(c.Args[1], c.Args[2])
	if err != nil {
		return "", err
	}
	vars := c.Args[3:]
	if len(vars) == 0 {
		for i, v := range vals {
			if v == "\x00" {
				vals[i] = ""
			}
		}
		return JoinList(vals), nil
	}
	n := 0
	for i, v := range vals {
		if i >= len(vars) {
			return "", errorf("different numbers of variable names and field specifiers")
		}
		if v == "\x00" {
			continue
		}
		if err := in.SetVar(vars[i], v); err != nil {
			return "", err
		}
		n++
	}
	if consumed == 0 && n == 0 && c.Args[1] == "" {
		return "-1", nil
	}
	return strconv.Itoa(n), nil
}

// scanString applies a scan format to s. Unset conversions are "\x00" so the
// caller can tell them from empty strings.
func scanString(s, f string) ([]string, int, error) {
	var out []string
	pos := 0
	skipSpace := func() {
		for pos < len(s) && isTclSpace(s[pos]) {
			pos++
		}
	}
	failed := false
	for i := 0; i < len(f); i++ {
		ch := f[i]
		if ch != '%' {
			if isTclSpace(ch) {
				skipSpace()
				continue
			}
			if !failed {
				if pos < len(s) && s[pos] == ch {
					pos++
				} else {
					failed = true
				}
			}
			continue
		}
		i++
		if i >= len(f) {
			return nil, 0, errorf("bad scan conversion character \"\"")
		}
		if f[i] == '%' {
			if !failed && pos < len(s) && s[pos] == '%' {
				pos++
			} else {
				failed = true
			}
			continue
		}
		suppress := false
		if f[i] == '*' {
			suppress = true
			i++
		}
		width := 0
		for i < len(f) && f[i] >= '0' && f[i] <= '9' {
			width = width*10 + int(f[i]-'0')
			i++
		}
		for i < len(f) && (f[i] == 'h' || f[i] == 'l' || f[i] == 'L') {
			i++
		}
		if i >= len(f) {
			return nil, 0, errorf("bad scan conversion character \"\"")
		}
		conv := f[i]
		var class func(byte) bool
		if conv == '[' {
			j := i + 1
			neg := false
			if j < len(f) && f[j] == '^' {
				neg = true
				j++
			}
			start := j
			if j < len(f) && f[j] == ']' {
				j++
			}
			for j < len(f) && f[j] != ']' {
				j++
			}
			set := f[start:j]
			i = j
			class = func(b byte) bool {
				in := false
				for k := 0; k < len(set); k++ {
					if k+2 < len(set) && set[k+1] == '-' {
						if b >= set[k] && b <= set[k+2] {
							in = true
						}
						k += 2
					} else if set[k] == b {
						in = true
					}
				}
				return in != neg
			}
		}
		limit := func() int {
			if width > 0 && pos+width < len(s) {
				return pos + width
			}
			return len(s)
		}
		emit := func(v string, ok bool) {
			if suppress {
				return
			}
			if !ok {
				out = append(out, "\x00")
				return
			}
			out = append(out, v)
		}
		if failed {
			emit("", false)
			continue
		}
		switch conv {
		case 'd', 'i', 'u', 'o', 'x', 'X':
			skipSpace()
			end, start := limit(), pos
			j := pos
			if j < end && (s[j] == '+' || s[j] == '-') {
				j++
			}
			base := 10
			switch conv {
			case 'o':
				base = 8
			case 'x', 'X':
				base = 16
			case 'i':
				if j+1 < end && s[j] == '0' && (s[j+1] == 'x' || s[j+1] == 'X') {
					base, j = 16, j+2
				} else if j < end && s[j] == '0' {
					base = 8
				}
			}
			if base == 16 && j+1 < end && s[j] == '0' && (s[j+1] == 'x' || s[j+1] == 'X') && conv != 'i' {
				j += 2
			}
			ds := j
			for j < end && validDigits(string(s[j]), base) {
				j++
			}
			if j == ds {
				failed = true
				emit("", false)
				continue
			}
			num, _ := new(big.Int).SetString(strings.TrimPrefix(strings.TrimPrefix(s[start:j], "+"), ""), 0)
			if num == nil {
				t := s[ds:j]
				num, _ = new(big.Int).SetString(t, base)
				if strings.HasPrefix(s[start:], "-") && num != nil {
					num.Neg(num)
				}
			}
			pos = j
			if num == nil {
				failed = true
				emit("", false)
				continue
			}
			emit(num.String(), true)
		case 'f', 'e', 'E', 'g', 'G':
			skipSpace()
			end, start := limit(), pos
			j := pos
			if j < end && (s[j] == '+' || s[j] == '-') {
				j++
			}
			digits := 0
			for j < end && s[j] >= '0' && s[j] <= '9' {
				j++
				digits++
			}
			if j < end && s[j] == '.' {
				j++
				for j < end && s[j] >= '0' && s[j] <= '9' {
					j++
					digits++
				}
			}
			if digits == 0 {
				failed = true
				emit("", false)
				continue
			}
			if j < end && (s[j] == 'e' || s[j] == 'E') {
				k := j + 1
				if k < end && (s[k] == '+' || s[k] == '-') {
					k++
				}
				if k < end && s[k] >= '0' && s[k] <= '9' {
					for k < end && s[k] >= '0' && s[k] <= '9' {
						k++
					}
					j = k
				}
			}
			n, ok := parseNumber(s[start:j])
			pos = j
			if !ok {
				failed = true
				emit("", false)
				continue
			}
			emit(formatFloat(n.float()), true)
		case 's':
			skipSpace()
			end := limit()
			j := pos
			for j < end && !isTclSpace(s[j]) {
				j++
			}
			if j == pos {
				failed = true
				emit("", false)
				continue
			}
			emit(s[pos:j], true)
			pos = j
		case 'c':
			if pos >= len(s) {
				failed = true
				emit("", false)
				continue
			}
			r, w := utf8.DecodeRuneInString(s[pos:])
			emit(strconv.Itoa(int(r)), true)
			pos += w
		case '[':
			end := limit()
			j := pos
			for j < end && class(s[j]) {
				j++
			}
			if j == pos {
				failed = true
				emit("", false)
				continue
			}
			emit(s[pos:j], true)
			pos = j
		case 'n':
			emit(strconv.Itoa(utf8.RuneCountInString(s[:pos])), true)
		default:
			return nil, 0, errorf("bad scan conversion character %q", string(conv))
		}
	}
	return out, pos, nil
}

// ---- subst ----

func cmdSubst(in *Interp, c *Call) (string, error) {
	args := c.Args[1:]
	var opt parse.SubstOptions
	for len(args) > 1 && strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "-nobackslashes":
			opt.NoBackslashes = true
		case "-nocommands":
			opt.NoCommands = true
		case "-novariables":
			opt.NoVariables = true
		default:
			return "", errorf("bad option %q: must be -nobackslashes, -nocommands, or -novariables", args[0])
		}
		args = args[1:]
	}
	if len(args) != 1 {
		return "", wrongArgs("subst ?-nobackslashes? ?-nocommands? ?-novariables? string")
	}
	var parts []parse.Part
	var ds []diag.Diagnostic
	if w := c.Word(len(c.Args) - 1); w != nil && w.Kind == parse.Braced {
		parts, ds = parse.ParseTemplateAt(in.file, args[0], opt, w.InnerPos.Line, w.InnerPos.Character, w.Conts)
	} else {
		parts, ds = parse.ParseTemplate(in.file, args[0], opt)
	}
	if len(ds) > 0 {
		return "", in.syntaxError(ds[0])
	}
	return in.evalParts(parts)
}

// ---- try / throw ----

func cmdThrow(in *Interp, c *Call) (string, error) {
	if err := checkArgs(c, 2, 2, "throw type message"); err != nil {
		return "", err
	}
	l, err := SplitList(c.Args[1])
	if err != nil {
		return "", err
	}
	if len(l) == 0 {
		return "", errorf("type must be non-empty list")
	}
	return "", &Exception{Code: CodeError, Value: c.Args[2], ErrorCode: c.Args[1]}
}

func tryErr(msg string, code ...string) error {
	e := errorf("%s", msg)
	e.ErrorCode = "TCL OPERATION TRY " + strings.Join(code, " ")
	return e
}

// during returns err with the options it superseded recorded under -during.
func during(err error, old []string) error {
	e, ok := err.(*Exception)
	if !ok {
		e = errorf("%v", err)
	}
	ne := *e
	ne.Extra = nil
	for i := 0; i+1 < len(e.Extra); i += 2 {
		if e.Extra[i] != "-during" {
			ne.Extra = append(ne.Extra, e.Extra[i], e.Extra[i+1])
		}
	}
	ne.Extra = append(ne.Extra, "-during", JoinList(old))
	return &ne
}

func cmdTry(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgs("try body ?handler ...? ?finally script?")
	}
	type handler struct {
		kind string // on, trap
		code Code
		pat  []string
		vars []string
		body int
	}
	var hs []handler
	finally := -1
	fallthru := false
	n := len(c.Args)
	for i := 2; i < n; i++ {
		kind, err := ensembleKind(c.Args[i], []string{"finally", "on", "trap"})
		if err != nil {
			return "", err
		}
		switch kind {
		case "finally":
			if i+2 < n {
				return "", tryErr("finally clause must be last", "FINALLY", "NONTERMINAL")
			} else if i+1 == n {
				return "", tryErr(`wrong # args to finally clause: must be "... finally script"`, "FINALLY", "ARGUMENT")
			}
			i++
			finally = i
		default:
			h := handler{kind: kind}
			if i+4 > n {
				if kind == "on" {
					return "", tryErr(`wrong # args to on clause: must be "... on code variableList script"`, "ON", "ARGUMENT")
				}
				return "", tryErr(`wrong # args to trap clause: must be "... trap pattern variableList script"`, "TRAP", "ARGUMENT")
			}
			if kind == "on" {
				code, ok := parseCode(c.Args[i+1])
				if !ok {
					return "", errorf("bad completion code %q: must be ok, error, return, break, continue, or an integer", c.Args[i+1])
				}
				h.code = code
			} else {
				h.code = CodeError
				p, err := SplitList(c.Args[i+1])
				if err != nil {
					return "", tryErr(fmt.Sprintf("bad prefix '%s': must be a list", c.Args[i+1]), "TRAP", "EXNFORMAT")
				}
				h.pat = p
			}
			vars, err := SplitList(c.Args[i+2])
			if err != nil {
				return "", err
			}
			h.vars = vars
			h.body = i + 3
			fallthru = c.Args[i+3] == "-"
			hs = append(hs, h)
			i += 3
		}
	}
	if fallthru {
		return "", tryErr(`last non-finally clause must not have a body of "-"`, "BADFALLTHROUGH")
	}
	savedCur, savedDepth, savedCall := in.cur, in.depth, in.call
	r, err := in.evalBody(c, 1)
	in.cur, in.depth, in.call = savedCur, savedDepth, savedCall
	if e, ok := err.(*Exception); ok && e.Code == CodeError && !c.inline {
		addContext(err, "%q body line %d", c.Args[0], e.Line)
	}
	code, val, opts := exceptionInfo(r, err)
	if err == nil {
		opts = append(opts, in.okExtra...)
	}
	result, rerr := r, err
	found := false
	for k, h := range hs {
		if !found {
			if h.code != code {
				continue
			}
			if code == CodeError {
				ec := ""
				for j := 0; j+1 < len(opts); j += 2 {
					if opts[j] == "-errorcode" {
						ec = opts[j+1]
					}
				}
				el, lerr := SplitList(ec)
				if lerr != nil || len(el) < len(h.pat) {
					continue
				}
				ok := true
				for j := range h.pat {
					if el[j] != h.pat[j] {
						ok = false
					}
				}
				if !ok {
					continue
				}
			}
			found = true
		}
		if c.Args[h.body] == "-" {
			continue
		}
		if len(h.vars) > 0 {
			if verr := in.SetVar(h.vars[0], val); verr != nil {
				result, rerr = "", during(verr, opts)
				break
			}
		}
		if len(h.vars) > 1 {
			if verr := in.SetVar(h.vars[1], JoinList(opts)); verr != nil {
				result, rerr = "", during(verr, opts)
				break
			}
		}
		result, rerr = in.evalBody(c, h.body)
		if e, ok := rerr.(*Exception); ok && e.Code == CodeError {
			if !c.inline {
				addContext(rerr, "%q handler line %d", c.Args[0]+" ... "+c.Args[h.body-3], e.Line)
			}
			rerr = during(rerr, opts)
		}
		_ = k
		break
	}
	if finally >= 0 {
		_, ferr := in.evalBody(c, finally)
		if ferr != nil {
			if e, ok := ferr.(*Exception); ok && e.Code == CodeError {
				if !c.inline {
					addContext(ferr, "%q body line %d", c.Args[0]+" ... finally", e.Line)
				}
				_, _, old := exceptionInfo(result, rerr)
				return "", during(ferr, old)
			}
			return "", ferr
		}
	}
	return result, rerr
}

// ensembleKind resolves an abbreviation of one of names, with Tcl's message
// for a handler type.
func ensembleKind(s string, names []string) (string, error) {
	hit, n := "", 0
	for _, nm := range names {
		if nm == s {
			return nm, nil
		}
		if s != "" && strings.HasPrefix(nm, s) {
			hit = nm
			n++
		}
	}
	if n == 1 {
		return hit, nil
	}
	kind := "bad"
	if n > 1 {
		kind = "ambiguous"
	}
	e := errorf("%s handler type %q: must be %s", kind, s, strings.Join(names[:len(names)-1], ", ")+", or "+names[len(names)-1])
	e.ErrorCode = "TCL LOOKUP INDEX handler type " + QuoteElement(s, false)
	return "", e
}

// ---- apply ----

func cmdApply(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgs("apply lambdaExpr ?arg ...?")
	}
	lam, err := SplitList(c.Args[1])
	if err != nil || len(lam) < 2 || len(lam) > 3 {
		e := errorf("can't interpret %q as a lambda expression", c.Args[1])
		e.ErrorCode = "TCL VALUE LAMBDA"
		return "", e
	}
	nsName := "::"
	if len(lam) == 3 {
		nsName = lam[2]
		if !strings.HasPrefix(nsName, "::") {
			nsName = "::" + nsName
		}
	}
	ns := in.findNS(nsName, false)
	if ns == nil {
		e := errorf("namespace %q not found", nsName)
		e.ErrorCode = "TCL LOOKUP NAMESPACE " + nsName
		return "", e
	}
	plist, err := SplitList(lam[0])
	if err != nil {
		return "", addContext(err, "parsing lambda expression %q", c.Args[1])
	}
	params, err := parseParams(plist)
	if err != nil {
		if e, ok := err.(*Exception); ok {
			e.addInfo("\n    (parsing lambda expression \"" + c.Args[1] + "\")")
		}
		return "", err
	}
	p := &procDef{name: "apply lambdaExpr", ns: ns, body: lam[1], file: in.file, lambda: c.Args[1], params: params, skip: 1}
	if w := c.Word(1); w != nil && w.Kind == parse.Braced {
		if f, ok := in.topSource(); ok {
			// The lambda text is itself a list whose second word is the
			// body, so the body's position is known.
			if ws := parse.ParseListAt(in.file, c.Args[1], w.InnerPos.Line, w.InnerPos.Character, w.Conts); len(ws) >= 2 {
				if bw := ws[1]; bw.Kind == parse.Braced {
					p.abs, p.file = true, f
					p.bodyPos, p.conts = bw.InnerPos, bw.Conts
				}
			}
		}
	}
	call := &Call{Args: c.Args, Cmd: c.Cmd, Pos: c.Pos, expanded: true, words: c.words}
	return in.callProc(p, call)
}

// ---- file (path manipulation only; the interpreter has no file system) ----

func cmdFile(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgs("file subcommand ?arg ...?")
	}
	sub, a := c.Args[1], c.Args[2:]
	one := func() (string, error) {
		if len(a) != 1 {
			return "", wrongArgs("file " + sub + " name")
		}
		return a[0], nil
	}
	switch sub {
	case "join":
		if len(a) == 0 {
			return "", wrongArgs("file join name ?name ...?")
		}
		return pathJoin(a), nil
	case "dirname":
		p, err := one()
		if err != nil {
			return "", err
		}
		return pathDir(p), nil
	case "tail":
		p, err := one()
		if err != nil {
			return "", err
		}
		return pathTail(p), nil
	case "extension":
		p, err := one()
		if err != nil {
			return "", err
		}
		t := pathTail(p)
		if i := strings.LastIndexByte(t, '.'); i >= 0 {
			return t[i:], nil
		}
		return "", nil
	case "rootname":
		p, err := one()
		if err != nil {
			return "", err
		}
		t := pathTail(p)
		if i := strings.LastIndexByte(t, '.'); i >= 0 {
			return p[:len(p)-(len(t)-i)], nil
		}
		return p, nil
	case "split":
		p, err := one()
		if err != nil {
			return "", err
		}
		var out []string
		if strings.HasPrefix(p, "/") {
			out = append(out, "/")
		}
		for _, s := range strings.Split(p, "/") {
			if s != "" {
				out = append(out, s)
			}
		}
		return JoinList(out), nil
	case "pathtype":
		p, err := one()
		if err != nil {
			return "", err
		}
		if strings.HasPrefix(p, "/") {
			return "absolute", nil
		}
		return "relative", nil
	case "separator":
		return "/", nil
	case "nativename":
		return one()
	case "normalize":
		p, err := one()
		if err != nil {
			return "", err
		}
		return pathClean(p), nil
	case "exists", "isfile", "isdirectory", "readable":
		p, err := one()
		if err != nil {
			return "", err
		}
		if st, ok := in.opts.Resolver.(interface {
			Exists(path, from string) (exists, dir bool)
		}); ok {
			ex, dir := st.Exists(p, in.file)
			switch sub {
			case "isdirectory":
				return boolStr(ex && dir), nil
			case "isfile":
				return boolStr(ex && !dir), nil
			}
			return boolStr(ex), nil
		}
		return "0", nil
	}
	return "", errorf("file %s is not available: the interpreter has no file system access", sub)
}

func pathJoin(parts []string) string {
	var out string
	for _, p := range parts {
		if p == "" {
			continue
		}
		if strings.HasPrefix(p, "/") {
			out = ""
		}
		if out != "" && !strings.HasSuffix(out, "/") {
			out += "/"
		}
		out += strings.TrimLeft(p, "/")
		if strings.HasPrefix(p, "/") && out == "" {
			out = "/"
		}
		if strings.HasPrefix(p, "/") && !strings.HasPrefix(out, "/") {
			out = "/" + out
		}
	}
	for strings.Contains(out, "//") {
		out = strings.ReplaceAll(out, "//", "/")
	}
	if len(out) > 1 {
		out = strings.TrimRight(out, "/")
	}
	return out
}

func pathDir(p string) string {
	p = strings.TrimRight(p, "/")
	i := strings.LastIndexByte(p, '/')
	switch {
	case i < 0:
		return "."
	case i == 0:
		return "/"
	}
	return strings.TrimRight(p[:i], "/")
}

func pathTail(p string) string {
	p = strings.TrimRight(p, "/")
	return p[strings.LastIndexByte(p, '/')+1:]
}

func pathClean(p string) string {
	abs := strings.HasPrefix(p, "/")
	var stack []string
	for _, s := range strings.Split(p, "/") {
		switch s {
		case "", ".":
		case "..":
			if len(stack) > 0 && stack[len(stack)-1] != ".." {
				stack = stack[:len(stack)-1]
			} else if !abs {
				stack = append(stack, "..")
			}
		default:
			stack = append(stack, s)
		}
	}
	r := strings.Join(stack, "/")
	if abs {
		return "/" + r
	}
	if r == "" {
		return "."
	}
	return r
}

// maxFormatWidth bounds the width and precision of one conversion so a script
// cannot ask format for gigabytes of padding.
const maxFormatWidth = 1 << 20

func fieldWidth(spec string) int {
	i := 1
	for i < len(spec) && strings.IndexByte("-+ 0#", spec[i]) >= 0 {
		i++
	}
	n, _ := strconv.Atoi(spec[i:])
	return n
}

func cmdFpclassify(in *Interp, c *Call) (string, error) {
	if err := checkArgs(c, 1, 1, "fpclassify floatValue"); err != nil {
		return "", err
	}
	n, ok := parseNumber(c.Args[1])
	if !ok {
		e := errorf("expected number but got %q", c.Args[1])
		e.ErrorCode = "TCL VALUE NUMBER"
		return "", e
	}
	f := n.float()
	switch {
	case math.IsNaN(f):
		return "nan", nil
	case math.IsInf(f, 0):
		return "infinite", nil
	case f == 0:
		return "zero", nil
	case math.Abs(f) < 2.2250738585072014e-308:
		return "subnormal", nil
	}
	return "normal", nil
}

// cmdUnknown is the default unknown handler: it defines a command listed in
// auto_index by running its script, and otherwise reports the command as
// invalid.
func cmdUnknown(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgs("unknown cmdName ?arg ...?")
	}
	name := c.Args[1]
	if v := in.lookupGlobalVar("auto_index"); v != nil && v.isArray {
		if script, ok := v.arr[name]; ok {
			if _, err := in.Eval(script); err != nil {
				return "", err
			}
			if _, _, ok := in.findCmd(name); ok {
				return in.Call(c.Args[1:]...)
			}
		}
	}
	e := errorf("invalid command name %q", name)
	e.ErrorCode = "TCL LOOKUP COMMAND " + QuoteElement(name, false)
	return "", e
}
