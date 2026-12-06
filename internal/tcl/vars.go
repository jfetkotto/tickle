package tcl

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
}

func newFrame(caller *frame, level int, ns *namespace) *frame {
	return &frame{vars: map[string]*variable{}, level: level, caller: caller, ns: ns}
}

// splitVarName splits "name(index)" into its parts. A name without a
// trailing ")" or without "(" is a scalar.
func splitVarName(s string) (name, index string, isElem bool) {
	if strings.HasSuffix(s, ")") {
		if i := strings.IndexByte(s, '('); i > 0 {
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
		m[tail] = v
	}
	return v
}

// GetVar reads a variable, which may be "name" or "name(index)".
func (in *Interp) GetVar(full string) (string, error) {
	name, idx, elem := splitVarName(full)
	v := in.lookup(name, false)
	if elem {
		if v == nil || !v.isArray {
			if v != nil && v.defined {
				return "", errorf("can't read %q: variable isn't array", full)
			}
			return "", errorf("can't read %q: no such variable", full)
		}
		s, ok := v.arr[idx]
		if !ok {
			return "", errorf("can't read %q: no such element in array", full)
		}
		return s, nil
	}
	if v == nil || (!v.defined && !v.isArray) {
		return "", errorf("can't read %q: no such variable", full)
	}
	if v.isArray {
		return "", errorf("can't read %q: variable is array", full)
	}
	return v.val, nil
}

// SetVar assigns a variable, which may be "name" or "name(index)".
func (in *Interp) SetVar(full, val string) error {
	name, idx, elem := splitVarName(full)
	v := in.lookup(name, true)
	if elem {
		if v.defined {
			return errorf("can't set %q: variable isn't array", full)
		}
		if !v.isArray {
			v.isArray = true
			v.arr = map[string]string{}
		}
		v.arr[idx] = val
		return nil
	}
	if v.isArray {
		return errorf("can't set %q: variable is array", full)
	}
	v.val = val
	v.defined = true
	return nil
}

// VarExists reports whether a variable (or array element) is set.
func (in *Interp) VarExists(full string) bool {
	name, idx, elem := splitVarName(full)
	v := in.lookup(name, false)
	if v == nil {
		return false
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

// UnsetVar removes a variable or an array element.
func (in *Interp) UnsetVar(full string) error {
	name, idx, elem := splitVarName(full)
	m, tail := in.resolveVar(name, false)
	var v *variable
	if m != nil {
		v = m[tail]
	}
	if v == nil || (!v.defined && !v.isArray) {
		return errorf("can't unset %q: no such variable", full)
	}
	if elem {
		if !v.isArray {
			return errorf("can't unset %q: variable isn't array", full)
		}
		if _, ok := v.arr[idx]; !ok {
			return errorf("can't unset %q: no such element in array", full)
		}
		delete(v.arr, idx)
		return nil
	}
	delete(m, tail)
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
	if in.depth >= in.opts.MaxDepth {
		return "", errorf("too many nested evaluations (infinite loop?)")
	}
	f := newFrame(in.cur, in.cur.level+1, p.ns)
	f.procName = p.name
	f.args = c.Args
	args := c.Args[1:]
	for i, pr := range p.params {
		switch {
		case pr.name == "args" && i == len(p.params)-1:
			rest := []string{}
			if i < len(args) {
				rest = args[i:]
			}
			f.vars["args"] = &variable{val: JoinList(rest), defined: true}
			args = nil
		case i < len(args):
			f.vars[pr.name] = &variable{val: args[i], defined: true}
		case pr.hasDef:
			f.vars[pr.name] = &variable{val: pr.def, defined: true}
		default:
			return "", errorf("wrong # args: should be %q", p.usage())
		}
	}
	if len(args) > len(p.params) && !(len(p.params) > 0 && p.params[len(p.params)-1].name == "args") {
		return "", errorf("wrong # args: should be %q", p.usage())
	}
	saved := in.cur
	in.cur = f
	defer func() { in.cur = saved }()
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
		addContext(e, "procedure %q line %d", f.args[0], e.Line)
	}
	switch e.Code {
	case CodeReturn:
		e.Level--
		if e.Level > 0 {
			return e.Value, e
		}
		switch e.ReturnCode {
		case CodeOK:
			return e.Value, nil
		case CodeError:
			ne := &Exception{Code: CodeError, Value: e.Value, ErrorCode: e.ErrorCode, Pos: e.Pos}
			ne.setInfo(e.ErrorInfo)
			return "", ne
		default:
			return "", &Exception{Code: e.ReturnCode, Value: e.Value}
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

func (p *procDef) usage() string {
	parts := []string{p.name}
	for _, pr := range p.params {
		if pr.hasDef {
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
	cs, err := in.parseText(p.body, p.file, p.bodyPos.Line, p.bodyPos.Character)
	if err != nil {
		return nil, err
	}
	if in.procScripts == nil {
		in.procScripts = map[*procDef]*scriptT{}
	}
	in.procScripts[p] = cs
	return cs, nil
}
