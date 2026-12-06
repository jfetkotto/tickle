package tickle

import (
	"sort"
	"strings"
)

// variable is a scalar or an array. Frames share *variable values for
// upvar and global, so a link is just the same pointer under another name.
type variable struct {
	val     string
	arr     map[string]string
	isArray bool
	defined bool // a scalar that has been set
	// isConst marks a constant made by const. consts marks constant elements.
	isConst bool
	consts  map[string]bool
	// traces apply to the variable (for an array, to all its elements);
	// elemTraces to single elements. tracing is set while one runs.
	traces     []*varTrace
	elemTraces map[string][]*varTrace
	tracing    bool
	epoch      int // counts unsets of the whole variable
	// searches are the active array searches; hasDef and def are the array's
	// default value for elements that do not exist.
	searches []*arraySearch
	hasDef   bool
	def      string
	// linkArr and linkKey make the variable an upvar link to one element of
	// an array. arrGone and nsGone mark an array and a namespace variable
	// that were deleted while a link to them lived on.
	nlinks          int
	linkArr         *variable
	linkKey         string
	arrGone, nsGone bool
	// declared marks a namespace variable made by "variable", which info
	// vars lists even before it is set.
	declared bool
	// home is the frame whose exit unsets the variable, when it is local.
	home *frame
}

type frame struct {
	vars     map[string]*variable
	level    int
	caller   *frame
	procName string
	args     []string
	// ns is the namespace commands and qualified names resolve in. nsFrame
	// marks a "namespace eval" frame, whose variables are the namespace's.
	ns      *namespace
	nsFrame bool
	// order is the order the procedure's arguments were declared in.
	order []string
	// fake marks the stand-in frame EvalArgAs makes.
	fake bool
	// links are the names in vars that upvar linked to another variable.
	links map[string]bool
	// oo is the method call the frame runs, for self and next.
	oo  *ooCall
	def *ooDef // set on a definition script's frame
	// tail is a pending tailcall, run once the procedure has returned.
	tail *tailcallInfo
}

func (f *frame) markLink(name string) {
	if f.links == nil {
		f.links = map[string]bool{}
	}
	f.links[name] = true
}

func newFrame(caller *frame, level int, ns *namespace) *frame {
	return &frame{vars: map[string]*variable{}, level: level, caller: caller, ns: ns}
}

// splitVarName splits "name(index)" into its parts. A name without a
// trailing ")" or without "(" is a scalar.
func splitVarName(s string) (name, index string, isElem bool) {
	if strings.HasSuffix(s, ")") {
		if i := strings.IndexByte(s, '('); i >= 0 {
			return s[:i], s[i+1 : len(s)-1], true
		}
	}
	return s, "", false
}

// lookup finds the variable for name, which may be namespace qualified.
func (in *Interp) lookup(name string, create bool) *variable {
	m, tail := in.resolveVar(name, create)
	if m == nil {
		return nil
	}
	v := m[tail]
	if v == nil && create {
		v = &variable{}
		if !strings.Contains(name, "::") {
			v.home = in.cur
		}
		m[tail] = v
	}
	return v
}

// readVar reads a variable. A variable or element that does not exist is
// reported by exists being false, not as an error. Read traces run first when
// fire is set, so a trace may create the value, as in Tcl.
func (in *Interp) readVar(full string, fire bool) (val string, exists bool, err error) {
	name, idx, elem := splitVarName(full)
	v := in.lookup(name, false)
	if v == nil {
		return "", false, nil
	}
	if v.linkArr != nil {
		if elem {
			return "", false, nil
		}
		v, idx, elem = v.linkArr, v.linkKey, true
	}
	if fire && v.hasTraces() && !(elem && !v.isArray) {
		epoch := v.epoch
		if err := in.runTraces(v, name, idx, elem, "read", "can't read "+quote(full)); err != nil {
			return "", false, err
		}
		// A trace may have unset the variable.
		if elem && v.epoch != epoch {
			return "", false, nil
		}
		if nv := in.lookup(name, false); nv == nil {
			return "", false, nil
		} else if nv.linkArr == nil {
			v = nv
		}
	}
	if elem {
		if !v.isArray {
			return "", false, nil
		}
		s, ok := v.arr[idx]
		if !ok && v.hasDef {
			return v.def, true, nil
		}
		return s, ok, nil
	}
	if v.isArray {
		return "", false, errorf("can't read %q: variable is array", full)
	}
	return v.val, v.defined, nil
}

func quote(s string) string { return `"` + s + `"` }

// GetVar reads a variable, which may be "name" or "name(index)".
func (in *Interp) GetVar(full string) (string, error) {
	s, ok, err := in.readVar(full, true)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", in.noSuchVar(full, "read")
	}
	return s, nil
}

// noSuchVar is the error for reading or unsetting something that is not set.
func (in *Interp) noSuchVar(full, op string) error {
	name, _, elem := splitVarName(full)
	if elem {
		if v := in.lookup(name, false); v != nil && v.isArray {
			e := errorf("can't %s %q: no such element in array", op, full)
			e.ErrorCode = "TCL READ VARNAME"
			return e
		} else if v != nil && v.defined {
			return errorf("can't %s %q: variable isn't array", op, full)
		}
	}
	e := errorf("can't %s %q: no such variable", op, full)
	e.ErrorCode = "TCL LOOKUP VARNAME " + name
	return e
}

// SetVar assigns a variable, which may be "name" or "name(index)".
func (in *Interp) SetVar(full, val string) error {
	name, idx, elem := splitVarName(full)
	v := in.lookup(name, true)
	if v == nil {
		return errorf("can't set %q: parent namespace doesn't exist", full)
	}
	if v.nsGone {
		return errorf("can't set %q: upvar refers to variable in deleted namespace", full)
	}
	if v.linkArr != nil {
		if elem {
			return errorf("can't set %q: variable isn't array", full)
		}
		if v.linkArr.arrGone {
			return errorf("can't set %q: upvar refers to element in deleted array", full)
		}
		v, idx, elem = v.linkArr, v.linkKey, true
	}
	if v.isConst && !(elem && v.defined) {
		return constErr("set", full)
	}
	if elem {
		if v.defined {
			return errorf("can't set %q: variable isn't array", full)
		}
		if !v.isArray {
			v.isArray = true
			v.arrGone = false
			v.arr = map[string]string{}
		}
		if c, ok := v.consts[idx]; ok && c {
			return constErr("set", full)
		}
		if _, had := v.arr[idx]; !had {
			// Adding an element ends the array's searches.
			v.searches = nil
		}
		v.arr[idx] = val
	} else {
		if v.isArray {
			return errorf("can't set %q: variable is array", full)
		}
		v.val = val
		v.defined = true
	}
	if v.hasTraces() {
		return in.runTraces(v, name, idx, elem, "write", "can't set "+quote(full))
	}
	return nil
}

func constErr(op, full string) *Exception {
	e := errorf("can't %s %q: variable is a constant", op, full)
	switch op {
	case "unset":
		e.ErrorCode = "TCL UNSET CONST"
	case "incr":
		e.ErrorCode = "TCL WRITE CONST"
	default:
		e.ErrorCode = "TCL WRITE VARNAME"
	}
	return e
}

// varDefined reports whether a variable (or array element) is set, without
// running traces. An array counts as set.
func (in *Interp) varDefined(full string) bool {
	name, idx, elem := splitVarName(full)
	v := in.lookup(name, false)
	if v == nil {
		return false
	}
	if v.linkArr != nil {
		if elem {
			return false
		}
		v, idx, elem = v.linkArr, v.linkKey, true
	}
	if elem {
		if !v.isArray {
			return false
		}
		_, ok := v.arr[idx]
		return ok
	}
	return v.defined || v.isArray
}

// VarExists is varDefined after running read traces, as Tcl's info exists
// does.
func (in *Interp) VarExists(full string) bool {
	_, _, _ = in.readVar(full, true)
	return in.varDefined(full)
}

// UnsetVar removes a variable or an array element.
func (in *Interp) UnsetVar(full string) error {
	name, idx, elem := splitVarName(full)
	m, tail := in.resolveVar(name, false)
	var v *variable
	if m != nil {
		v = m[tail]
	}
	if v != nil && v.linkArr != nil {
		if elem {
			return errorf("can't unset %q: variable isn't array", full)
		}
		tv := v.linkArr
		if tv.arrGone || !tv.isArray {
			return errorf("can't unset %q: no such variable", full)
		}
		if _, ok := tv.arr[v.linkKey]; !ok {
			return errorf("can't unset %q: no such variable", full)
		}
		delete(tv.arr, v.linkKey)
		tv.searches = nil
		if tv.hasTraces() {
			in.unsetTraces(tv, name, v.linkKey, true)
		}
		delete(tv.elemTraces, v.linkKey)
		return nil
	}
	if v == nil || (!v.defined && !v.isArray) {
		if v != nil && !elem && v.hasTraces() {
			ts := v.traces
			v.traces = nil
			in.unsetTraces(&variable{traces: ts}, name, "", false)
		}
		return errorf("can't unset %q: no such variable", full)
	}
	if v.isConst {
		return constErr("unset", full)
	}
	if elem {
		if !v.isArray {
			return errorf("can't unset %q: variable isn't array", full)
		}
		if _, ok := v.arr[idx]; !ok {
			if ts := v.elemTraces[idx]; len(ts) > 0 {
				delete(v.elemTraces, idx)
				in.unsetTraces(&variable{elemTraces: map[string][]*varTrace{idx: ts}}, name, idx, true)
			}
			return errorf("can't unset %q: no such element in array", full)
		}
		delete(v.arr, idx)
		v.searches = nil
		if v.hasTraces() {
			in.unsetTraces(v, name, idx, true)
		} else {
			delete(v.elemTraces, idx)
		}
		return nil
	}
	v.declared = false
	v.epoch++
	wasArray := v.isArray
	if v.isArray {
		v.arrGone = true
	}
	linked := in.cur != in.global && v.home != in.cur
	if in.cur == in.global && !strings.Contains(name, "::") && in.cur.links[tail] {
		linked = true
	}
	if v.nlinks > 0 {
		linked = true
	}
	if linked {
		// A linked variable (global, upvar, namespace) is emptied in
		// place so the variable it names is unset for everyone, and the
		// link stays.
		v.val, v.defined, v.isArray, v.arr = "", false, false, nil
	} else {
		delete(m, tail)
	}
	if v.hasTraces() {
		tmp := &variable{traces: v.traces, elemTraces: v.elemTraces, isArray: wasArray}
		if linked {
			v.traces, v.elemTraces = nil, nil
		}
		in.unsetAll(tmp, name)
	}
	return nil
}

// VarNames returns the names of the current frame's variables, sorted.
func (in *Interp) VarNames() []string {
	var out []string
	for n, v := range in.cur.vars {
		if v.defined || v.isArray {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// callProc runs a user defined procedure.
func (in *Interp) callProc(p *procDef, c *Call) (string, error) {
	in.tailOut = nil
	r, err := in.callProcBody(p, c)
	tc := in.tailOut
	in.tailOut = nil
	if tc != nil && err == nil {
		// The procedure is gone: run the command in its caller's place.
		if p.ns != nil && p.ns.dead {
			e := errorf("namespace %q not found", p.ns.name)
			e.ErrorCode = "TCL LOOKUP NAMESPACE " + p.ns.name
			return "", e
		}
		in.forceCmd = tc.cmd
		r, err = in.invoke(&Call{Args: tc.words, expanded: true})
	}
	return r, err
}

func (in *Interp) callProcBody(p *procDef, c *Call) (string, error) {
	if in.depth >= in.opts.MaxDepth {
		return "", errorf("too many nested evaluations (infinite loop?)")
	}
	f := newFrame(in.cur, in.cur.level+1, p.ns)
	f.procName = p.name
	f.args = c.Args
	cc := in.nextOO
	in.nextOO = nil
	if cc != nil {
		f.oo = cc
		f.ns = cc.obj.ns
		if cc.name == "<constructor>" && strings.Contains(c.Args[0], " ") {
			// "info level" shows the creating command as separate words.
			f.args = append(strings.Fields(c.Args[0]), c.Args[1:]...)
		}
		if pc := in.cur.oo; pc != nil && pc != cc && cc.idx > 0 && pc.obj == cc.obj && pc.name == cc.name && in.cur.caller != nil {
			// A method reached through next runs for the same caller.
			f.caller = in.cur.caller
		}
	}
	args := c.Args[1+p.skip:]
	for _, pr := range p.params {
		f.order = append(f.order, pr.name)
	}
	for i, pr := range p.params {
		switch {
		case pr.name == "args" && i == len(p.params)-1:
			rest := []string{}
			if i < len(args) {
				rest = args[i:]
			}
			f.vars["args"] = &variable{val: JoinList(rest), defined: true, home: f}
			args = nil
		case i < len(args):
			f.vars[pr.name] = &variable{val: args[i], defined: true, home: f}
		case pr.hasDef:
			f.vars[pr.name] = &variable{val: pr.def, defined: true, home: f}
		default:
			return "", wrongArgs(p.usage(procLabel(p, c)))
		}
	}
	if len(args) > len(p.params) && !(len(p.params) > 0 && p.params[len(p.params)-1].name == "args") {
		return "", wrongArgs(p.usage(procLabel(p, c)))
	}
	if cc != nil {
		in.ooLinkVars(f, cc)
	}
	saved := in.cur
	in.cur = f
	sf, sp, sl := in.execFrame, in.execProc, in.execLambda
	in.execFrame, in.execProc, in.execLambda = f, p, p.lambda
	typ, file := "proc", ""
	if p.abs {
		typ, file = "source", p.file
	}
	defer func() {
		in.tailOut = f.tail
		in.cur = saved
		in.unsetLocals(f)
		in.execFrame, in.execProc, in.execLambda = sf, sp, sl
	}()
	defer in.pushFrame(typ, file)()
	s, err := in.parseBodyAt(p)
	if err != nil {
		return "", err
	}
	r, err := in.evalScriptUnit(s)
	if err == nil {
		return r, nil
	}
	e, ok := err.(*Exception)
	if !ok {
		return r, err
	}
	if e.Code == CodeError {
		if p.lambda != "" {
			text := p.lambda
			if len(text) > 60 {
				text = text[:60] + "..."
			}
			addContext(e, "lambda term %q line %d", text, e.Line)
		} else if cc != nil {
			m := cc.chain[cc.idx]
			switch {
			case m.owner != nil && cc.name == "<constructor>":
				addContext(e, "class %q constructor line %d", m.owner.obj.name, e.Line)
			case m.owner != nil && cc.name == "<destructor>":
				addContext(e, "class %q destructor line %d", m.owner.obj.name, e.Line)
			case m.owner != nil:
				addContext(e, "class %q method %q line %d", m.owner.obj.name, cc.name, e.Line)
			default:
				addContext(e, "object %q method %q line %d", cc.obj.name, cc.name, e.Line)
			}
		} else {
			addContext(e, "procedure %q line %d", f.args[0], e.Line)
		}
	}
	switch e.Code {
	case CodeReturn:
		e.Level--
		if e.Level > 0 {
			return e.Value, e
		}
		switch e.ReturnCode {
		case CodeOK:
			in.okExtra = e.Extra
			return e.Value, nil
		case CodeError:
			ne := &Exception{Code: CodeError, Value: e.Value, ErrorCode: e.ErrorCode, Pos: e.Pos, Extra: e.Extra}
			ne.setInfo(e.ErrorInfo)
			return "", ne
		default:
			return "", &Exception{Code: e.ReturnCode, Value: e.Value, Extra: e.Extra}
		}
	case CodeBreak, CodeContinue:
		word := "break"
		if e.Code == CodeContinue {
			word = "continue"
		}
		ne := errorf(`invoked "%s" outside of a loop`, word)
		ne.started = true
		ne.ErrorInfo = ne.Value
		return "", addContext(ne, "procedure %q line 1", f.args[0])
	}
	return r, err
}

func (p *procDef) usage(name string) string {
	parts := []string{name}
	for i, pr := range p.params {
		if i == len(p.params)-1 && pr.name == "args" && !pr.hasDef {
			parts = append(parts, "?arg ...?")
		} else if pr.hasDef {
			parts = append(parts, "?"+pr.name+"?")
		} else {
			parts = append(parts, pr.name)
		}
	}
	return strings.Join(parts, " ")
}

func (in *Interp) parseBodyAt(p *procDef) (s *scriptT, err error) {
	saved := in.file
	in.file = p.file
	defer func() { in.file = saved }()
	if cs, ok := in.procScripts[p]; ok {
		return cs, nil
	}
	cs, err := in.parseTextAt(p.body, p.file, p.bodyPos.Line, p.bodyPos.Character, p.conts)
	if err != nil {
		return nil, err
	}
	if in.procScripts == nil {
		in.procScripts = map[*procDef]*scriptT{}
	}
	in.procScripts[p] = cs
	return cs, nil
}

// procLabel is the name a procedure's usage message starts with: the words
// it was invoked by, and for a lambda the apply command with its argument.
func procLabel(p *procDef, c *Call) string {
	if p.method {
		if p.skip == 1 {
			return c.Args[0] + " " + c.Args[1]
		}
		return c.Args[0]
	}
	if p.name == "apply lambdaExpr" {
		return JoinList([]string{c.Args[0]}) + " lambdaExpr"
	}
	return JoinList([]string{c.Args[0]})
}

// readForUpdate reads a variable the way append, lappend and incr do: an
// element of a variable that does not exist yet makes it an array first, so
// read traces on the variable still fire.
func (in *Interp) readForUpdate(full string, fire bool) (string, bool, error) {
	if name, _, elem := splitVarName(full); elem {
		if v := in.lookup(name, false); v != nil && !v.isArray && !v.defined {
			v.isArray, v.arr = true, map[string]string{}
		}
	}
	return in.readVar(full, fire)
}
