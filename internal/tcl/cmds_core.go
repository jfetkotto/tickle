package tcl

import (
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/jfetkotto/upfparse/internal/tcl/parse"
)

func wrongArgs(usage string) error {
	e := errorf("wrong # args: should be %q", usage)
	e.ErrorCode = "TCL WRONGARGS"
	return e
}

func wrongArgsRaw(msg string) error {
	e := errorf("%s", msg)
	e.ErrorCode = "TCL WRONGARGS"
	return e
}

func checkArgs(c *Call, min, max int, usage string) error {
	n := len(c.Args) - 1
	if n < min || (max >= 0 && n > max) {
		return wrongArgs(usage)
	}
	return nil
}

func registerCore(in *Interp) {
	for name, fn := range map[string]CmdFunc{
		"set": cmdSet, "unset": cmdUnset, "incr": cmdIncr, "append": cmdAppend,
		"expr": cmdExpr, "if": cmdIf, "while": cmdWhile, "for": cmdFor, "foreach": cmdForeach,
		"break": cmdBreak, "continue": cmdContinue, "return": cmdReturn, "error": cmdError,
		"catch": cmdCatch, "proc": cmdProc, "global": cmdGlobal, "upvar": cmdUpvar,
		"uplevel": cmdUplevel, "eval": cmdEval, "puts": cmdPuts, "info": cmdInfo,
		"trace": cmdTrace, "const": cmdConst, "rename": cmdRename, "namespace": cmdNamespace, "variable": cmdVariable, "source": cmdSource, "concat": cmdConcat,
	} {
		in.Register(name, fn)
	}
	registerLists(in)
	registerStrings(in)
	registerDict(in)
	registerRegexp(in)
	registerMisc(in)
	registerExtra(in)
}

func cmdSet(in *Interp, c *Call) (string, error) {
	if err := checkArgs(c, 1, 2, "set varName ?newValue?"); err != nil {
		return "", err
	}
	if len(c.Args) == 3 {
		name, _, elem := splitVarName(c.Args[1])
		var v0 *variable
		epoch := 0
		if elem {
			if v0 = in.lookup(name, false); v0 != nil {
				epoch = v0.epoch
			}
		}
		if err := in.SetVar(c.Args[1], c.Args[2]); err != nil {
			return "", err
		}
		if v0 != nil && v0.epoch != epoch {
			// A write trace unset the array: nothing is left to return.
			return "", nil
		}
		// A write trace may have changed or removed the value.
		if v, ok, _ := in.readVar(c.Args[1], false); ok {
			return v, nil
		}
		return "", nil
	}
	return in.GetVar(c.Args[1])
}

func cmdUnset(in *Interp, c *Call) (string, error) {
	args := c.Args[1:]
	complain := true
	if len(args) > 0 && args[0] == "-nocomplain" {
		complain, args = false, args[1:]
	}
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	for _, name := range args {
		if err := in.UnsetVar(name); err != nil && complain {
			return "", err
		}
	}
	return "", nil
}

func cmdIncr(in *Interp, c *Call) (string, error) {
	if err := checkArgs(c, 1, 2, "incr varName ?increment?"); err != nil {
		return "", err
	}
	inc := intNum(1)
	if len(c.Args) == 3 {
		n, ok := parseNumber(c.Args[2])
		if !ok || !n.isInt() {
			return "", addContext(expectedInt(c.Args[2]), "reading increment")
		}
		inc = n
	}
	cur := intNum(0)
	if s, ok, err := in.readForUpdate(c.Args[1], true); err != nil {
		return "", err
	} else if ok {
		n, ok := parseNumber(s)
		if !ok || !n.isInt() {
			if l, lerr := SplitList(s); lerr == nil && len(l) > 1 {
				return "", errorf("expected integer but got a list")
			}
			return "", errorf("expected integer but got %q", s)
		}
		cur = n
	}
	r := arith("+", cur, inc).n.String()
	if err := in.SetVar(c.Args[1], r); err != nil {
		if e, ok := err.(*Exception); ok && e.ErrorCode == "TCL WRITE VARNAME" && strings.HasSuffix(e.Value, "variable is a constant") {
			return "", constErr("incr", c.Args[1])
		}
		return "", err
	}
	return r, nil
}

// expectedInt is the error for a value that is not an integer. A string that
// is a list of several elements is called a list, as in Tcl.
func expectedInt(s string) *Exception {
	what := fmt.Sprintf("%q", s)
	if l, err := SplitList(s); err == nil && len(l) > 1 {
		what = "a list"
	} else {
		what = `"` + s + `"`
	}
	e := errorf("expected integer but got %s", what)
	e.ErrorCode = "TCL VALUE NUMBER"
	return e
}

// expectedFloat is the error for a value that is not a number.
func expectedFloat(s string) *Exception {
	what := `"` + s + `"`
	if l, err := SplitList(s); err == nil && len(l) > 1 {
		what = "a list"
	}
	e := errorf("expected floating-point number but got %s", what)
	e.ErrorCode = "TCL VALUE NUMBER"
	return e
}

func cmdAppend(in *Interp, c *Call) (string, error) {
	if err := checkArgs(c, 1, -1, "append varName ?value ...?"); err != nil {
		return "", err
	}
	cur := ""
	if s, ok, err := in.readForUpdate(c.Args[1], false); err != nil {
		return "", err
	} else if ok {
		cur = s
	} else if len(c.Args) == 2 {
		return "", errorf("can't read %q: no such variable", c.Args[1])
	}
	cur += strings.Join(c.Args[2:], "")
	if err := in.SetVar(c.Args[1], cur); err != nil {
		return "", err
	}
	return cur, nil
}

func cmdExpr(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgs("expr arg ?arg ...?")
	}
	if len(c.Args) == 2 {
		return in.exprAt(c.Args[1], in.exprBaseOf(c.Word(1)))
	}
	return in.Expr(strings.Join(c.Args[1:], " "))
}

// ifCheck finds structural errors in the clauses of an if command, which Tcl
// reports before evaluating anything.
func ifCheck(args []string) error {
	i := 1
	for {
		if i >= len(args) {
			return errorf("wrong # args: no expression after %q argument", args[i-1])
		}
		i++
		if i < len(args) && args[i] == "then" {
			i++
		}
		if i >= len(args) {
			return errorf("wrong # args: no script following %q argument", args[i-1])
		}
		i++
		if i >= len(args) {
			return nil
		}
		switch args[i] {
		case "elseif":
			i++
			continue
		case "else":
			i++
			if i >= len(args) {
				return errorf("wrong # args: no script following \"else\" argument")
			}
		}
		if i != len(args)-1 {
			return errorf("wrong # args: extra words after \"else\" clause in \"if\" command")
		}
		return nil
	}
}

func cmdIf(in *Interp, c *Call) (string, error) {
	args := c.Args
	if err := ifCheck(args); err != nil {
		return "", err
	}
	i := 1
	for {
		if i >= len(args) {
			return "", errorf("wrong # args: no expression after %q argument", args[i-1])
		}
		cond, err := in.exprBoolWord(c, i)
		if err != nil {
			return "", err
		}
		i++
		if i < len(args) && args[i] == "then" {
			i++
		}
		if i >= len(args) {
			return "", errorf("wrong # args: no script following %q argument", args[i-1])
		}
		if cond {
			return in.evalBody(c, i)
		}
		i++
		if i >= len(args) {
			return "", nil
		}
		switch args[i] {
		case "elseif":
			i++
			continue
		case "else":
			i++
			if i >= len(args) {
				return "", errorf("wrong # args: no script following \"else\" argument")
			}
			if i != len(args)-1 {
				return "", errorf("wrong # args: extra words after \"else\" clause in \"if\" command")
			}
			return in.evalBody(c, i)
		}
		if i != len(args)-1 {
			return "", errorf("wrong # args: extra words after \"else\" clause in \"if\" command")
		}
		return in.evalBody(c, i)
	}
}

// loopBody evaluates a loop body and says what the loop should do next.
func (in *Interp) loopBody(c *Call, i int, name string) (stop bool, err error) {
	if err := in.tick(); err != nil {
		return true, err
	}
	_, err = in.evalBody(c, i)
	if err == nil {
		return false, nil
	}
	if e, ok := err.(*Exception); ok {
		switch e.Code {
		case CodeBreak:
			return true, nil
		case CodeContinue:
			return false, nil
		}
	}
	if e, ok := err.(*Exception); ok && e.Code == CodeError && !c.inline {
		addContext(err, "%q body line %d", name, e.Line)
	}
	return true, err
}

func cmdWhile(in *Interp, c *Call) (string, error) {
	if err := checkArgs(c, 2, 2, "while test command"); err != nil {
		return "", err
	}
	for {
		ok, err := in.exprBoolWord(c, 1)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", nil
		}
		stop, err := in.loopBody(c, 2, "while")
		if err != nil || stop {
			return "", err
		}
	}
}

func cmdFor(in *Interp, c *Call) (string, error) {
	if err := checkArgs(c, 4, 4, "for start test next command"); err != nil {
		return "", err
	}
	if _, err := in.evalBody(c, 1); err != nil {
		return "", c.context(err, `"for" initial command`)
	}
	for {
		ok, err := in.exprBoolWord(c, 2)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", nil
		}
		stop, err := in.loopBody(c, 4, "for")
		if err != nil || stop {
			return "", err
		}
		if _, err := in.evalBody(c, 3); err != nil {
			if e, ok := err.(*Exception); ok && e.Code == CodeBreak {
				return "", nil
			}
			return "", c.context(err, `"for" loop-end command`)
		}
	}
}

func cmdForeach(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 4 || len(c.Args)%2 != 0 {
		return "", wrongArgs("foreach varList list ?varList list ...? command")
	}
	type group struct {
		vars  []string
		items []string
	}
	var groups []group
	maxIter := 0
	for i := 1; i < len(c.Args)-1; i += 2 {
		vars, err := SplitList(c.Args[i])
		if err != nil {
			return "", err
		}
		if len(vars) == 0 {
			return "", errorf("foreach varlist is empty")
		}
		items, err := SplitList(c.Args[i+1])
		if err != nil {
			return "", err
		}
		groups = append(groups, group{vars, items})
		if n := (len(items) + len(vars) - 1) / len(vars); n > maxIter {
			maxIter = n
		}
	}
	last := len(c.Args) - 1
	for it := 0; it < maxIter; it++ {
		for _, g := range groups {
			for k, v := range g.vars {
				val := ""
				if idx := it*len(g.vars) + k; idx < len(g.items) {
					val = g.items[idx]
				}
				if err := in.SetVar(v, val); err != nil {
					return "", addContext(err, "setting foreach loop variable %q", v)
				}
			}
		}
		stop, err := in.loopBody(c, last, "foreach")
		if err != nil || stop {
			return "", err
		}
	}
	return "", nil
}

func cmdBreak(in *Interp, c *Call) (string, error) {
	if err := checkArgs(c, 0, 0, "break"); err != nil {
		return "", err
	}
	return "", errBreak
}

func cmdContinue(in *Interp, c *Call) (string, error) {
	if err := checkArgs(c, 0, 0, "continue"); err != nil {
		return "", err
	}
	return "", errContinue
}

func parseCode(s string) (Code, bool) {
	switch s {
	case "ok":
		return CodeOK, true
	case "error":
		return CodeError, true
	case "return":
		return CodeReturn, true
	case "break":
		return CodeBreak, true
	case "continue":
		return CodeContinue, true
	}
	n, ok := parseNumber(s)
	if !ok || !n.isInt() || !n.big().IsInt64() || n.big().Int64() != int64(int32(n.big().Int64())) {
		return 0, false
	}
	return Code(n.big().Int64()), true
}

func cmdReturn(in *Interp, c *Call) (string, error) {
	e := &Exception{Code: CodeReturn, ReturnCode: CodeOK, Level: 1}
	args := c.Args[1:]
	if len(args)%2 == 1 {
		e.Value = args[len(args)-1]
		args = args[:len(args)-1]
	}
	set := func(k, v string) error {
		switch k {
		case "-code":
			code, ok := parseCode(v)
			if !ok {
				return errorf("bad completion code %q: must be ok, error, return, break, continue, or an integer", v)
			}
			e.ReturnCode = code
		case "-level":
			n, err := wideArg(v)
			if err != nil || n < 0 {
				return errorf("bad -level value: expected non-negative integer but got %q", v)
			}
			e.Level = int(n)
		case "-errorcode":
			e.ErrorCode, e.HasCode = v, true
		case "-errorinfo":
			e.ErrorInfo = v
		default:
			for i := 0; i+1 < len(e.Extra); i += 2 {
				if e.Extra[i] == k {
					e.Extra[i+1] = v
					return nil
				}
			}
			e.Extra = append(e.Extra, k, v)
		}
		return nil
	}
	for i := 0; i+1 < len(args); i += 2 {
		if args[i] == "-options" {
			kv, err := SplitList(args[i+1])
			if err != nil || len(kv)%2 != 0 {
				return "", errorf("expected dict but got %q", args[i+1])
			}
			for j := 0; j < len(kv); j += 2 {
				if err := set(kv[j], kv[j+1]); err != nil {
					return "", err
				}
			}
			continue
		}
		if err := set(args[i], args[i+1]); err != nil {
			return "", err
		}
	}
	if e.Level == 0 {
		switch e.ReturnCode {
		case CodeOK:
			in.okExtra = e.Extra
			return e.Value, nil
		case CodeError:
			ne := &Exception{Code: CodeError, Value: e.Value, ErrorCode: e.codeOrNone(), HasCode: true, Extra: e.Extra}
			if e.ErrorInfo != "" {
				ne.setInfo(e.ErrorInfo)
			}
			return "", ne
		}
		return "", &Exception{Code: e.ReturnCode, Value: e.Value, Extra: e.Extra}
	}
	return "", e
}

func (e *Exception) codeOrNone() string {
	if e.ErrorCode == "" && !e.HasCode {
		return "NONE"
	}
	return e.ErrorCode
}

func orNone(s string) string {
	if s == "" {
		return "NONE"
	}
	return s
}

func cmdError(in *Interp, c *Call) (string, error) {
	if err := checkArgs(c, 1, 3, "error message ?errorInfo? ?errorCode?"); err != nil {
		return "", err
	}
	e := &Exception{Code: CodeError, Value: c.Args[1], ErrorCode: "NONE"}
	if len(c.Args) > 2 {
		e.setInfo(c.Args[2])
	}
	if len(c.Args) > 3 {
		e.ErrorCode, e.HasCode = c.Args[3], true
	}
	return "", e
}

func cmdCatch(in *Interp, c *Call) (string, error) {
	if err := checkArgs(c, 1, 3, "catch script ?resultVarName? ?optionVarName?"); err != nil {
		return "", err
	}
	savedCur, savedDepth, savedCall := in.cur, in.depth, in.call
	r, err := in.evalBody(c, 1)
	in.cur, in.depth, in.call = savedCur, savedDepth, savedCall
	code, r, opts := exceptionInfo(r, err)
	if err == nil {
		opts = append(opts, in.okExtra...)
	}
	if code == CodeError {
		in.setErrorGlobals(r, opts)
	}
	if len(c.Args) > 2 {
		if err := in.SetVar(c.Args[2], r); err != nil {
			return "", err
		}
	}
	if len(c.Args) > 3 {
		if err := in.SetVar(c.Args[3], JoinList(opts)); err != nil {
			return "", err
		}
	}
	return strconv.Itoa(int(code)), nil
}

func cmdProc(in *Interp, c *Call) (string, error) {
	if err := checkArgs(c, 3, 3, "proc name args body"); err != nil {
		return "", err
	}
	plist, err := SplitList(c.Args[2])
	if err != nil {
		return "", err
	}
	if qual, _, q := splitQualified(strings.TrimLeft(c.Args[1], ":")); q && qual != "" {
		base := in.cur.ns
		if strings.HasPrefix(c.Args[1], "::") {
			base = in.globalNS
		}
		if base.walk(nsSegments(qual), false) == nil {
			return "", errorf("can't create procedure %q: unknown namespace", c.Args[1])
		}
	}
	key, ns := in.defineKey(c.Args[1])
	p := &procDef{name: key, ns: ns, body: c.Args[3], file: in.file}
	if w := c.Word(3); w != nil && w.InnerPos.Line >= 0 {
		p.bodyPos, p.conts = w.InnerPos, w.Conts
		if f, ok := in.topSource(); ok && w.Kind == parse.Braced {
			p.abs, p.file = true, f
		}
	}
	params, err := parseParams(plist)
	if err != nil {
		return "", err
	}
	p.params = params
	if old, ok := in.cmds[key]; ok {
		delete(in.cmds, key)
		in.fireCommandTraces(old, key, "", "delete")
	}
	in.cmds[key] = &command{name: key, proc: p}
	return "", nil
}

func cmdGlobal(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", nil
	}
	if in.cur == in.global {
		return "", nil
	}
	for _, n := range c.Args[1:] {
		_, tail, _ := splitQualified(n)
		v := in.globalNS.lookupOrCreate(strings.TrimPrefix(n, "::"))
		if ex := in.cur.vars[tail]; ex != nil && ex != v && (ex.defined || ex.isArray) && !in.cur.links[tail] {
			return "", errorf("variable %q already exists", tail)
		}
		in.cur.vars[tail] = v
		v.nlinks++
		in.cur.markLink(tail)
	}
	return "", nil
}

// levelFrame reads a level argument of uplevel and upvar. isLevel is false
// when the word does not look like a level at all, so a caller that makes the
// level optional treats it as the first word of the command.
func (in *Interp) levelFrame(spec string) (f *frame, isLevel bool, err error) {
	bad := errorf("bad level %q", spec)
	if spec == "" {
		return nil, false, nil
	}
	intOf := func(s string) (int, bool) {
		n, ok := parseNumber(s)
		if !ok || !n.isInt() || !n.big().IsInt64() {
			return 0, false
		}
		v := n.big().Int64()
		if v < math.MinInt32 || v > math.MaxInt32 {
			return 0, false
		}
		return int(v), true
	}
	switch {
	case spec[0] == '#':
		n, ok := intOf(spec[1:])
		if !ok || n < 0 {
			return nil, true, bad
		}
		for f := in.cur; f != nil; f = f.caller {
			if f.level == n {
				return f, true, nil
			}
		}
		return nil, true, bad
	case spec[0] >= '0' && spec[0] <= '9', spec[0] == '-' && len(spec) > 1 && spec[1] >= '0' && spec[1] <= '9':
		n, ok := intOf(spec)
		if !ok {
			if pn, isNum := parseNumber(spec); !isNum || !pn.isInt() {
				return nil, false, nil
			}
		}
		if !ok || n < 0 {
			return nil, true, bad
		}
		f := in.cur
		for ; n > 0 && f != nil; n-- {
			f = f.caller
		}
		if f == nil {
			return nil, true, bad
		}
		return f, true, nil
	}
	return nil, false, nil
}

// frameAt resolves a level argument: "#n" is absolute, a plain number is
// relative to the current frame.
func (in *Interp) frameAt(spec string) (*frame, bool) {
	f, _, err := in.levelFrame(spec)
	return f, err == nil && f != nil
}

func cmdUpvar(in *Interp, c *Call) (string, error) {
	args := c.Args[1:]
	if len(args) < 2 {
		return "", wrongArgs("upvar ?level? otherVar localVar ?otherVar localVar ...?")
	}
	f := in.cur.caller
	if len(args)%2 == 0 && f == nil {
		return "", errorf("bad level \"1\"")
	}
	if len(args)%2 == 1 {
		lf, isLevel, err := in.levelFrame(args[0])
		if err != nil {
			return "", err
		}
		if !isLevel {
			return "", errorf("bad level %q", args[0])
		}
		f, args = lf, args[1:]
	}
	for i := 0; i < len(args); i += 2 {
		other, local := args[i], args[i+1]
		if _, _, elem := splitVarName(local); elem {
			return "", errorf("bad variable name %q: can't create a scalar variable that looks like an array element", local)
		}
		// The target is found from the frame the level names.
		saved := in.cur
		in.cur = f
		oname, oidx, oelem := splitVarName(other)
		v := in.lookup(oname, true)
		in.cur = saved
		if v == nil {
			return "", errorf("bad variable name %q", other)
		}
		if oelem {
			if v.linkArr != nil || v.defined {
				return "", errorf("can't upvar from variable %q: variable isn't array", other)
			}
			if !v.isArray {
				v.isArray, v.arr = true, map[string]string{}
			}
			v = &variable{linkArr: v, linkKey: oidx}
		}
		localMap, ltail := in.cur.vars, local
		localNS := (*namespace)(nil)
		if qual, tail, q := splitQualified(local); q {
			var ns *namespace
			if qual == "" {
				ns = in.globalNS
			} else {
				ns = in.findNS(qual, false)
			}
			if ns == nil {
				return "", errorf("can't create %q: parent namespace doesn't exist", local)
			}
			localMap, ltail, localNS = ns.vars, tail, ns
		}
		if (in.cur.nsFrame || in.cur == in.global) && localNS == nil && !oelem && v.home != nil && v.home.procName != "" {
			return "", errorf("bad variable name %q: can't create namespace variable that refers to procedure variable", local)
		}
		if existing := localMap[ltail]; in.cur == in.global && existing != nil && existing != v && localNS == nil && !in.cur.links[ltail] && (existing.defined || existing.isArray) {
			// At the global level an existing variable of that name stays.
			continue
		}
		if existing := localMap[ltail]; existing != nil && existing != v && localNS == nil && !in.cur.links[ltail] {
			if existing.defined || existing.isArray {
				return "", errorf("variable %q already exists", local)
			}
			if existing.hasTraces() {
				return "", errorf("variable %q has traces: can't use for upvar", local)
			}
		}
		if existing := localMap[ltail]; existing != nil && existing == v && localNS == nil {
			if in.cur.links[ltail] {
				continue
			}
			e := errorf("can't upvar from variable to itself")
			e.ErrorCode = "TCL UPVAR SELF"
			return "", e
		}
		localMap[ltail] = v
		v.nlinks++
		if localNS == nil {
			in.cur.markLink(ltail)
		}
	}
	return "", nil
}

func cmdUplevel(in *Interp, c *Call) (string, error) {
	args := c.Args[1:]
	if len(args) == 0 {
		return "", wrongArgs("uplevel ?level? command ?arg ...?")
	}
	f := in.cur.caller
	lf, isLevel, err := in.levelFrame(args[0])
	if err != nil {
		return "", err
	}
	if isLevel {
		f, args = lf, args[1:]
		if len(args) == 0 {
			return "", wrongArgs("uplevel ?level? command ?arg ...?")
		}
	} else if f == nil {
		return "", errorf("bad level \"1\"")
	}
	saved := in.cur
	in.cur = f
	defer func() { in.cur = saved }()
	var r string
	if len(args) == 1 {
		r, err = in.evalBody(c, len(c.Args)-1)
	} else {
		r, err = in.Eval(concatArgs(args))
	}
	if err != nil {
		if e, ok := err.(*Exception); ok && e.Code == CodeError {
			addContext(err, `"uplevel" body line %d`, e.Line)
		}
	}
	return r, err
}

// concatArgs is concat: elements joined by single spaces, each trimmed.
func concatArgs(args []string) string {
	var parts []string
	for _, a := range args {
		a = strings.TrimLeftFunc(a, func(r rune) bool { return r < 128 && isTclSpace(byte(r)) })
		for len(a) > 0 && isTclSpace(a[len(a)-1]) {
			bs := 0
			for k := len(a) - 2; k >= 0 && a[k] == '\\'; k-- {
				bs++
			}
			if bs%2 == 1 {
				break
			}
			a = a[:len(a)-1]
		}
		if a != "" {
			parts = append(parts, a)
		}
	}
	return strings.Join(parts, " ")
}

func cmdConcat(in *Interp, c *Call) (string, error) { return concatArgs(c.Args[1:]), nil }

func cmdEval(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgs("eval arg ?arg ...?")
	}
	var r string
	var err error
	if len(c.Args) == 2 {
		r, err = in.evalBody(c, 1)
	} else {
		r, err = in.Eval(concatArgs(c.Args[1:]))
	}
	if e, ok := err.(*Exception); ok && e.Code == CodeError {
		addContext(err, `"eval" body line %d`, e.Line)
	}
	return r, err
}

func cmdPuts(in *Interp, c *Call) (string, error) {
	args := c.Args[1:]
	nl := true
	if len(args) > 0 && args[0] == "-nonewline" {
		nl, args = false, args[1:]
	}
	if len(args) < 1 || len(args) > 2 {
		return "", wrongArgs("puts ?-nonewline? ?channel? string")
	}
	var w io.Writer = in.opts.Stdout
	text := args[len(args)-1]
	if len(args) == 2 {
		switch args[0] {
		case "stdout":
		case "stderr":
			w = in.opts.Stderr
		default:
			return "", errorf("can not find channel named %q", args[0])
		}
	}
	if w != nil {
		if nl {
			text += "\n"
		}
		_, _ = io.WriteString(w, text)
	}
	return "", nil
}

func cmdRename(in *Interp, c *Call) (string, error) {
	if err := checkArgs(c, 2, 2, "rename oldName newName"); err != nil {
		return "", err
	}
	cmd, old, ok := in.findCmd(c.Args[1])
	if !ok {
		verb := "rename"
		if c.Args[2] == "" {
			verb = "delete"
		}
		return "", errorf("can't %s %q: command doesn't exist", verb, c.Args[1])
	}
	if c.Args[2] != "" {
		if nk, _ := in.defineKey(c.Args[2]); in.cmds[nk] != nil {
			return "", errorf("can't rename to %q: command already exists", c.Args[2])
		}
	}
	if c.Args[2] == "" {
		in.fireCommandTraces(cmd, old, "", "delete")
		if cmd.onDelete != nil {
			cmd.onDelete()
		}
		in.removeCmdKeys(cmd)
		cmd.dead = true
		for _, t := range cmd.etraces {
			t.gone = true
		}
	} else {
		in.removeCmdKeys(cmd)
		in.cmds[old] = cmd
		nw, nns := in.defineKey(c.Args[2])
		if cmd.proc != nil && cmd.proc.ns != nns {
			p := *cmd.proc
			p.ns = nns
			cmd.proc = &p
		}
		in.cmds[nw] = cmd
		if cmd.ooObj != nil && cmd.ooKind == "object" {
			cmd.ooObj.name, cmd.ooObj.key = "::"+nw, nw
		}
		in.fireCommandTraces(cmd, old, nw, "rename")
		if in.cmds[old] == cmd && in.cmds[nw] == cmd {
			delete(in.cmds, old)
		}
		if cmd.ensemble != nil {
			cmd.ensemble.key = nw
		}
		for _, o := range in.cmds {
			if o.origin == old {
				o.origin = nw
			}
		}
	}
	in.dropDangling()
	return "", nil
}

func cmdSource(in *Interp, c *Call) (string, error) {
	if err := checkArgs(c, 1, 1, "source fileName"); err != nil {
		return "", err
	}
	if in.opts.Resolver == nil {
		return "", errorf("couldn't read file %q: no such file or directory", c.Args[1])
	}
	text, resolved, err := in.opts.Resolver.ReadFile(c.Args[1], in.file)
	if err != nil {
		return "", errorf("couldn't read file %q: %v", c.Args[1], err)
	}
	saved := in.scriptFile
	in.scriptFile = resolved
	defer func() { in.scriptFile = saved }()
	return in.EvalFile(resolved, text)
}

func boolStr(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

var _ = fmt.Sprintf

func sortStrings(s []string) { sort.Strings(s) }

// exceptionInfo describes how a script finished: its code, its result (or
// error message), and the option dictionary catch and try expose.
func exceptionInfo(r string, err error) (Code, string, []string) {
	if err == nil {
		return CodeOK, r, []string{"-code", "0", "-level", "0"}
	}
	e, ok := err.(*Exception)
	if !ok {
		e = errorf("%v", err)
	}
	switch e.Code {
	case CodeError:
		info := e.ErrorInfo
		if info == "" {
			info = e.Value
		}
		return CodeError, e.Value, append([]string{"-code", "1", "-level", "0", "-errorcode", e.codeOrNone(), "-errorstack", JoinList(e.Stack), "-errorinfo", info, "-errorline", strconv.Itoa(e.Pos.Line + 1)}, e.Extra...)
	case CodeReturn:
		opts := []string{"-code", strconv.Itoa(int(e.ReturnCode)), "-level", strconv.Itoa(e.Level)}
		if e.ReturnCode == CodeError {
			opts = append(opts, "-errorcode", e.codeOrNone())
		}
		return CodeReturn, e.Value, append(opts, e.Extra...)
	}
	return e.Code, e.Value, append([]string{"-code", strconv.Itoa(int(e.Code)), "-level", "0"}, e.Extra...)
}

// setErrorGlobals sets errorCode and errorInfo, which Tcl keeps for the last error.
func (in *Interp) setErrorGlobals(msg string, opts []string) {
	for i := 0; i+1 < len(opts); i += 2 {
		switch opts[i] {
		case "-errorcode":
			in.setGlobal("errorCode", opts[i+1])
		case "-errorinfo":
			in.setGlobal("errorInfo", opts[i+1])
		}
	}
}

// setGlobal sets a global scalar in place, so a "global" link to it still sees
// the new value.
func (in *Interp) setGlobal(name, val string) {
	if v, ok := in.globalNS.vars[name]; ok && !v.isArray {
		v.val, v.defined = val, true
		return
	}
	in.globalNS.vars[name] = &variable{val: val, defined: true}
}

// parseParams reads the formal parameters of a proc or lambda.
func parseParams(plist []string) ([]param, error) {
	var out []param
	for _, e := range plist {
		parts, err := SplitList(e)
		if err != nil {
			return nil, err
		}
		fail := func(msg string) error {
			ne := errorf("%s", msg)
			ne.ErrorCode = "TCL OPERATION PROCESSARGSPEC FORMALARGUMENTFORMAT"
			return ne
		}
		if len(parts) > 2 {
			return nil, fail(`too many fields in argument specifier "` + e + `"`)
		}
		if len(parts) == 0 || parts[0] == "" {
			return nil, fail("argument with no name")
		}
		name := parts[0]
		for i := 0; i < len(name)-1; i++ {
			if name[i] == '(' && name[len(name)-1] == ')' {
				return nil, fail(`formal parameter "` + name + `" is an array element`)
			}
			if name[i] == ':' && name[i+1] == ':' {
				return nil, fail(`formal parameter "` + name + `" is not a simple name`)
			}
		}
		pr := param{name: name}
		if len(parts) == 2 {
			pr.def, pr.hasDef = parts[1], true
		}
		out = append(out, pr)
	}
	return out, nil
}

// removeCmdKeys removes every name that refers to cmd.
func (in *Interp) removeCmdKeys(cmd *command) {
	for k, v := range in.cmds {
		if v == cmd {
			delete(in.cmds, k)
		}
	}
}
