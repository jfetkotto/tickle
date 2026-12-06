package tcl

import (
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

func wrongArgs(usage string) error {
	e := errorf("wrong # args: should be %q", usage)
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
		if err := in.SetVar(c.Args[1], c.Args[2]); err != nil {
			return "", err
		}
		return c.Args[2], nil
	}
	return in.GetVar(c.Args[1])
}

func cmdUnset(in *Interp, c *Call) (string, error) {
	args := c.Args[1:]
	complain := true
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "-nocomplain":
			complain = false
		case "--":
			args = args[1:]
			goto done
		default:
			goto done
		}
		args = args[1:]
	}
done:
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
	if s, ok, err := in.readVar(c.Args[1], true); err != nil {
		return "", err
	} else if ok {
		n, ok := parseNumber(s)
		if !ok || !n.isInt() {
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
	if s, ok, err := in.readVar(c.Args[1], false); err != nil {
		return "", err
	} else if ok {
		cur = s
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
	return in.Expr(strings.Join(c.Args[1:], " "))
}

func cmdIf(in *Interp, c *Call) (string, error) {
	args := c.Args
	i := 1
	for {
		if i >= len(args) {
			return "", errorf("wrong # args: no expression after %q argument", args[i-1])
		}
		cond, err := in.ExprBool(args[i])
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
		ok, err := in.ExprBool(c.Args[1])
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
		ok, err := in.ExprBool(c.Args[2])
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
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, false
	}
	return Code(n), true
}

func cmdReturn(in *Interp, c *Call) (string, error) {
	e := &Exception{Code: CodeReturn, ReturnCode: CodeOK, Level: 1}
	args := c.Args[1:]
	for len(args) >= 2 && strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "-code":
			code, ok := parseCode(args[1])
			if !ok {
				return "", errorf("bad completion code %q: must be ok, error, return, break, continue, or an integer", args[1])
			}
			e.ReturnCode = code
		case "-level":
			n, err := strconv.Atoi(args[1])
			if err != nil || n < 0 {
				return "", errorf("bad -level value: expected non-negative integer but got %q", args[1])
			}
			e.Level = n
		case "-errorcode":
			e.ErrorCode = args[1]
		case "-errorinfo":
			e.ErrorInfo = args[1]
		case "-options":
			// A dict of options, as caught by catch.
			kv, err := SplitList(args[1])
			if err != nil || len(kv)%2 != 0 {
				return "", errorf("expected dict but got %q", args[1])
			}
			for i := 0; i < len(kv); i += 2 {
				switch kv[i] {
				case "-code":
					if code, ok := parseCode(kv[i+1]); ok {
						e.ReturnCode = code
					}
				case "-level":
					if n, err := strconv.Atoi(kv[i+1]); err == nil {
						e.Level = n
					}
				case "-errorcode":
					e.ErrorCode = kv[i+1]
				case "-errorinfo":
					e.ErrorInfo = kv[i+1]
				}
			}
		default:
			return "", errorf("bad option %q: must be -code, -errorcode, -errorinfo, -level, or -options", args[0])
		}
		args = args[2:]
	}
	if len(args) > 1 {
		return "", wrongArgs("return ?-code code? ?-errorinfo info? ?-errorcode code? ?-level level? ?result?")
	}
	if len(args) == 1 {
		e.Value = args[0]
	}
	if e.Level == 0 {
		switch e.ReturnCode {
		case CodeOK:
			return e.Value, nil
		case CodeError:
			return "", &Exception{Code: CodeError, Value: e.Value, ErrorCode: orNone(e.ErrorCode), ErrorInfo: e.ErrorInfo}
		}
		return "", &Exception{Code: e.ReturnCode, Value: e.Value}
	}
	return "", e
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
		e.ErrorCode = c.Args[3]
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
	key, ns := in.defineKey(c.Args[1])
	p := &procDef{name: key, ns: ns, body: c.Args[3], file: in.file}
	if w := c.Word(3); w != nil && w.InnerPos.Line >= 0 {
		p.bodyPos = w.InnerPos
	}
	for _, e := range plist {
		parts, err := SplitList(e)
		if err != nil || len(parts) == 0 || len(parts) > 2 {
			return "", errorf("procedure %q has argument with no name", c.Args[1])
		}
		pr := param{name: parts[0]}
		if len(parts) == 2 {
			pr.def, pr.hasDef = parts[1], true
		}
		p.params = append(p.params, pr)
	}
	in.cmds[key] = &command{name: key, proc: p}
	return "", nil
}

func cmdGlobal(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgs("global varName ?varName ...?")
	}
	if in.cur == in.global {
		return "", nil
	}
	for _, n := range c.Args[1:] {
		_, tail, _ := splitQualified(n)
		v := in.globalNS.lookupOrCreate(strings.TrimLeft(n, ":"))
		in.cur.vars[tail] = v
	}
	return "", nil
}

// frameAt resolves a level argument of uplevel and upvar: "#n" is absolute,
// a plain number is relative to the current frame.
func (in *Interp) frameAt(spec string) (*frame, bool) {
	if strings.HasPrefix(spec, "#") {
		n, err := strconv.Atoi(spec[1:])
		if err != nil || n < 0 {
			return nil, false
		}
		for f := in.cur; f != nil; f = f.caller {
			if f.level == n {
				return f, true
			}
		}
		return nil, false
	}
	n, err := strconv.Atoi(spec)
	if err != nil || n < 0 {
		return nil, false
	}
	f := in.cur
	for ; n > 0 && f != nil; n-- {
		f = f.caller
	}
	return f, f != nil
}

func looksLikeLevel(s string) bool {
	if s == "" {
		return false
	}
	if s[0] == '#' {
		s = s[1:]
	}
	_, err := strconv.Atoi(s)
	return err == nil && s != ""
}

func cmdUpvar(in *Interp, c *Call) (string, error) {
	args := c.Args[1:]
	level := "1"
	if len(args)%2 == 1 && looksLikeLevel(args[0]) {
		level, args = args[0], args[1:]
	}
	if len(args) < 2 || len(args)%2 != 0 {
		return "", wrongArgs("upvar ?level? otherVar localVar ?otherVar localVar ...?")
	}
	f, ok := in.frameAt(level)
	if !ok {
		return "", errorf("bad level %q", level)
	}
	for i := 0; i < len(args); i += 2 {
		saved := in.cur
		in.cur = f
		v := in.lookup(args[i], true)
		in.cur = saved
		if v == nil {
			return "", errorf("bad variable name %q", args[i])
		}
		in.cur.vars[args[i+1]] = v
	}
	return "", nil
}

func cmdUplevel(in *Interp, c *Call) (string, error) {
	args := c.Args[1:]
	level := "1"
	if len(args) > 1 && looksLikeLevel(args[0]) {
		level, args = args[0], args[1:]
	}
	if len(args) == 0 {
		return "", wrongArgs("uplevel ?level? command ?arg ...?")
	}
	f, ok := in.frameAt(level)
	if !ok {
		return "", errorf("bad level %q", level)
	}
	saved := in.cur
	in.cur = f
	defer func() { in.cur = saved }()
	r, err := in.Eval(concatArgs(args))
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
		a = strings.TrimFunc(a, func(r rune) bool { return r < 128 && isTclSpace(byte(r)) })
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
	text := c.Args[1]
	if len(c.Args) > 2 {
		text = concatArgs(c.Args[1:])
	}
	r, err := in.Eval(text)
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
		return "", errorf("can't rename %q: command doesn't exist", c.Args[1])
	}
	delete(in.cmds, old)
	if c.Args[2] != "" {
		nw, _ := in.defineKey(c.Args[2])
		in.cmds[nw] = cmd
	}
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
	return in.EvalFile(resolved, text)
}

func cmdInfo(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgs("info subcommand ?arg ...?")
	}
	sub, args := c.Args[1], c.Args[2:]
	switch sub {
	case "exists":
		if len(args) != 1 {
			return "", wrongArgs("info exists varName")
		}
		return boolStr(in.VarExists(args[0])), nil
	case "commands", "procs":
		var out []string
		for _, n := range in.Commands() {
			if sub == "procs" && in.cmds[n].proc == nil {
				continue
			}
			if len(args) == 0 || globMatch(args[0], n, false) {
				out = append(out, n)
			}
		}
		return JoinList(out), nil
	case "vars", "locals":
		var out []string
		for _, n := range in.VarNames() {
			if len(args) == 0 || globMatch(args[0], n, false) {
				out = append(out, n)
			}
		}
		return JoinList(out), nil
	case "globals":
		var out []string
		for n, v := range in.globalNS.vars {
			if (v.defined || v.isArray) && (len(args) == 0 || globMatch(args[0], n, false)) {
				out = append(out, n)
			}
		}
		sort.Strings(out)
		return JoinList(out), nil
	case "level":
		if len(args) == 0 {
			return strconv.Itoa(in.cur.level), nil
		}
		n, err := strconv.Atoi(args[0])
		if err != nil {
			return "", errorf("expected integer but got %q", args[0])
		}
		f := in.cur
		if n <= 0 {
			n += in.cur.level
			for f != nil && f.level > n {
				f = f.caller
			}
		} else {
			for f != nil && f.level > n {
				f = f.caller
			}
		}
		if f == nil || f.level == 0 || f.args == nil {
			return "", errorf("bad level %q", args[0])
		}
		return JoinList(f.args), nil
	case "args", "body", "default":
		if len(args) < 1 {
			return "", wrongArgs("info " + sub + " procname")
		}
		cmd, _, ok := in.findCmd(args[0])
		if !ok || cmd.proc == nil {
			return "", errorf("%q isn't a procedure", args[0])
		}
		switch sub {
		case "body":
			return cmd.proc.body, nil
		case "args":
			var names []string
			for _, p := range cmd.proc.params {
				names = append(names, p.name)
			}
			return JoinList(names), nil
		}
		if len(args) != 3 {
			return "", wrongArgs("info default procname arg varname")
		}
		for _, p := range cmd.proc.params {
			if p.name == args[1] {
				if p.hasDef {
					if err := in.SetVar(args[2], p.def); err != nil {
						return "", err
					}
					return "1", nil
				}
				if err := in.SetVar(args[2], ""); err != nil {
					return "", err
				}
				return "0", nil
			}
		}
		return "", errorf("procedure %q doesn't have an argument %q", args[0], args[1])
	case "script":
		return in.file, nil
	case "patchlevel":
		return "8.6.13", nil
	case "tclversion":
		return "8.6", nil
	}
	return "", errorf("unknown or ambiguous subcommand %q: must be args, body, commands, default, exists, globals, level, locals, patchlevel, procs, script, tclversion, or vars", sub)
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
		return CodeError, e.Value, []string{"-code", "1", "-level", "0", "-errorcode", orNone(e.ErrorCode), "-errorinfo", info, "-errorline", strconv.Itoa(e.Pos.Line + 1)}
	case CodeReturn:
		opts := []string{"-code", strconv.Itoa(int(e.ReturnCode)), "-level", strconv.Itoa(e.Level)}
		if e.ReturnCode == CodeError {
			opts = append(opts, "-errorcode", orNone(e.ErrorCode))
		}
		return CodeReturn, e.Value, opts
	}
	return e.Code, e.Value, []string{"-code", strconv.Itoa(int(e.Code)), "-level", "0"}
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
