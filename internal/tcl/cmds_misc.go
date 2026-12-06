package tcl

import (
	"fmt"
	"math"
	"strings"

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

// ---- scan ----

// ---- subst ----

var substOpts = []string{"-backslashes", "-commands", "-variables", "-nobackslashes", "-nocommands", "-novariables"}

func cmdSubst(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgsRaw(`wrong # args: should be "subst ?-backslashes? ?-commands? ?-variables? string" or "subst ?-nobackslashes? ?-nocommands? ?-novariables? string"`)
	}
	pos, neg := 0, 0
	for _, a := range c.Args[1 : len(c.Args)-1] {
		var hits []string
		for _, o := range substOpts {
			if o == a {
				hits = []string{o}
				break
			}
			if a != "" && strings.HasPrefix(o, a) {
				hits = append(hits, o)
			}
		}
		if len(hits) != 1 {
			word := "bad"
			if len(hits) > 1 {
				word = "ambiguous"
			}
			e := errorf("%s option %q: must be -backslashes, -commands, -variables, -nobackslashes, -nocommands, or -novariables", word, a)
			e.ErrorCode = "TCL LOOKUP INDEX option"
			return "", e
		}
		switch hits[0] {
		case "-backslashes":
			pos |= 1
		case "-commands":
			pos |= 2
		case "-variables":
			pos |= 4
		case "-nobackslashes":
			neg |= 1
		case "-nocommands":
			neg |= 2
		case "-novariables":
			neg |= 4
		}
	}
	if pos != 0 && neg != 0 {
		return "", errorf("cannot combine positive and negative options")
	}
	flags := 7
	if pos != 0 {
		flags = pos
	} else {
		flags &^= neg
	}
	opt := parse.SubstOptions{NoBackslashes: flags&1 == 0, NoCommands: flags&2 == 0, NoVariables: flags&4 == 0}
	text := c.Args[len(c.Args)-1]
	var parts []parse.Part
	var ds []diag.Diagnostic
	if w := c.Word(len(c.Args) - 1); w != nil && w.Kind == parse.Braced {
		parts, ds = parse.ParseTemplateAt(in.file, text, opt, w.InnerPos.Line, w.InnerPos.Character, w.Conts)
	} else {
		parts, ds = parse.ParseTemplate(in.file, text, opt)
	}
	// A bracketed script that is not closed still runs the commands before
	// the break, as Tcl substitutes each part as it parses it.
	var lateErr error
	if len(ds) > 0 {
		last, _ := parts[len(parts)-1].(*parse.CommandSub)
		if len(parts) == 0 || last == nil || ds[0].Message != "missing close-bracket" {
			return "", in.syntaxError(ds[0])
		}
		lateErr = in.syntaxError(ds[0])
	}
	var sb strings.Builder
	for i, p := range parts {
		cs, ok := p.(*parse.CommandSub)
		if !ok {
			s, err := in.evalPart(p)
			if ex, isEx := err.(*Exception); isEx {
				switch ex.Code {
				case CodeBreak:
					return sb.String(), nil
				case CodeContinue:
					continue
				case CodeReturn:
					s, err = ex.Value, nil
				}
			}
			if err != nil {
				return "", err
			}
			sb.WriteString(s)
			continue
		}
		s, stop, err := in.substCommand(cs, lateErr != nil && i == len(parts)-1)
		if err != nil {
			return "", err
		}
		if stop {
			return sb.String(), nil
		}
		sb.WriteString(s)
		if i == len(parts)-1 && lateErr != nil {
			return "", lateErr
		}
	}
	return sb.String(), nil
}

// substCommand runs the commands of one [..] in subst. Commands from one
// that did not parse are not run. stop reports a break.
func (in *Interp) substCommand(cs *parse.CommandSub, incomplete bool) (res string, stop bool, err error) {
	cmds := cs.Script.Commands
	var synErr error
	if cs.Src != "" {
		s, ds := parse.ParseAt(in.file, cs.Src, cs.BodyPos.Line, cs.BodyPos.Character)
		if len(ds) > 0 {
			idx := 0
			for k, c := range s.Commands {
				if c.Pos.Line < ds[0].Range.Line || (c.Pos.Line == ds[0].Range.Line && c.Pos.Character <= ds[0].Range.Character) {
					idx = k
				}
			}
			if idx > len(cmds) {
				idx = len(cmds)
			}
			cmds = cmds[:idx]
			synErr = in.syntaxError(ds[0])
		} else if incomplete && len(cmds) > 0 {
			t := strings.TrimRight(cs.Src, " \t")
			if !strings.HasSuffix(t, ";") && !strings.HasSuffix(t, "\n") {
				cmds = cmds[:len(cmds)-1]
			}
		}
	}
	for _, cmd := range cmds {
		r, e := in.evalCommand(cmd)
		if e != nil {
			if ex, ok := e.(*Exception); ok {
				switch ex.Code {
				case CodeBreak:
					return res, true, nil
				case CodeContinue:
					return "", false, synErr
				case CodeReturn:
					return ex.Value, false, synErr
				}
			}
			return "", false, e
		}
		res = r
	}
	return res, false, synErr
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
