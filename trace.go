package tickle

import (
	"sort"
	"strings"
)

// varTrace is one variable trace: the operations it watches and the command
// prefix to run.
type varTrace struct {
	ops string // some of "array", "read", "write", "unset"
	cmd string
	// legacy traces come from "trace variable" and are called with one-letter
	// operations.
	legacy bool
	// fn, when set, is called in place of running cmd (vwait uses it).
	fn func()
}

func (t *varTrace) opName(op string) string {
	if t.legacy && len(op) > 0 {
		return op[:1]
	}
	return op
}

func (t *varTrace) has(op string) bool {
	for _, o := range strings.Fields(t.ops) {
		if o == op {
			return true
		}
	}
	return false
}

// live reports whether t is still attached, as one trace may remove another.
func (v *variable) live(t *varTrace, idx string, elem bool) bool {
	for _, x := range v.traces {
		if x == t {
			return true
		}
	}
	if elem {
		for _, x := range v.elemTraces[idx] {
			if x == t {
				return true
			}
		}
	}
	return false
}

func (v *variable) hasTraces() bool { return len(v.traces) > 0 || len(v.elemTraces) > 0 }

// collect returns the traces that apply to an access, most recently added
// first, those on the array before those on its element.
func (v *variable) collect(idx string, elem bool, op string) []*varTrace {
	var out []*varTrace
	for _, t := range v.traces {
		if t.has(op) {
			out = append(out, t)
		}
	}
	if elem {
		for _, t := range v.elemTraces[idx] {
			if t.has(op) {
				out = append(out, t)
			}
		}
	}
	return out
}

// runTraces runs the read or write traces for an access. An error from a
// trace becomes the error of the access, prefixed by prefix.
func (in *Interp) runTraces(v *variable, name, idx string, elem bool, op, prefix string) error {
	if v.tracing {
		return nil
	}
	list := v.collect(idx, elem, op)
	if len(list) == 0 {
		return nil
	}
	v.tracing = true
	defer func() { v.tracing = false }()
	for _, t := range list {
		if !v.live(t, idx, elem) {
			continue
		}
		if err := in.callTrace(t, name, idx, elem, op); err != nil {
			if e, ok := err.(*Exception); ok && e.Code == CodeError {
				if !e.stackLogged {
					addContext(e, "%s trace on %q", op, name)
				}
				ne := *e
				ne.Value = prefix + ": " + e.Value
				return &ne
			}
			return err
		}
	}
	return nil
}

func (in *Interp) callTrace(t *varTrace, name, idx string, elem bool, op string) error {
	if !elem {
		idx = ""
	}
	if t.fn != nil {
		t.fn()
		return nil
	}
	// The command is a script to which the three arguments are appended.
	_, err := in.nonNRE(func() (string, error) { return in.Eval(t.cmd + " " + JoinList([]string{name, idx, t.opName(op)})) })
	return err
}

// unsetTraces runs unset traces for an element or a variable that has just
// been removed. Errors are ignored, as Tcl does.
func (in *Interp) unsetTraces(v *variable, name, idx string, elem bool) {
	list := v.collect(idx, elem, "unset")
	// Traces are cleared before they run, so one may add a new trace.
	if elem {
		delete(v.elemTraces, idx)
	} else {
		v.traces = nil
	}
	was := v.tracing
	v.tracing = true
	defer func() { v.tracing = was }()
	for _, t := range list {
		_ = in.callTrace(t, name, idx, elem, "unset")
	}
}

// unsetAll runs the unset traces of a variable that is going away: those on
// each element of an array, then those on the variable.
func (in *Interp) unsetAll(v *variable, name string) {
	in.unsetTraces(v, name, "", false)
	if v.isArray {
		keys := make([]string, 0, len(v.elemTraces))
		for k := range v.elemTraces {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			in.unsetTraces(&variable{elemTraces: v.elemTraces}, name, k, true)
		}
	}
}

// unsetLocals runs the unset traces of a frame's variables as it exits.
func (in *Interp) unsetLocals(f *frame) {
	var names []string
	for n, v := range f.vars {
		if v.home == f && v.hasTraces() {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	for _, n := range names {
		v := f.vars[n]
		delete(f.vars, n)
		in.unsetAll(v, n)
	}
}

var traceOps = []string{"array", "read", "unset", "write"}

// parseTraceOps reads an operation list for a variable trace.
func parseTraceOps(arg string, words []string, what string) ([]string, error) {
	if len(words) == 0 {
		return nil, errorf("bad operation list %q: must be one or more of %s", arg, joinOr(what2(what)))
	}
	var out []string
	for _, w := range words {
		ok := false
		for _, o := range what2(what) {
			if w == o {
				ok = true
			}
		}
		if !ok {
			e := errorf("bad operation %q: must be %s", w, joinOr(what2(what)))
			e.ErrorCode = "TCL LOOKUP TRACE_OPERATION " + w
			return nil, e
		}
		out = append(out, w)
	}
	return out, nil
}

func what2(kind string) []string {
	switch kind {
	case "command":
		return []string{"delete", "rename"}
	case "execution":
		return []string{"enter", "leave", "enterstep", "leavestep"}
	}
	return traceOps
}

func canonOps(ops []string, order []string) string {
	var out []string
	for _, o := range order {
		for _, x := range ops {
			if x == o {
				out = append(out, o)
				break
			}
		}
	}
	return strings.Join(out, " ")
}

func cmdTrace(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgs("trace option ?arg ...?")
	}
	sub, err := matchWord(c.Args[1], []string{"add", "info", "remove", "variable", "vdelete", "vinfo"}, "option", true)
	if err != nil {
		return "", err
	}
	a := c.Args[2:]
	switch sub {
	case "variable", "vdelete", "vinfo":
		return in.legacyTrace(sub, a)
	case "add", "remove", "info":
		if len(a) < 1 {
			if sub == "info" {
				return "", wrongArgs("trace info type name")
			}
			return "", wrongArgs("trace " + sub + " type ?arg ...?")
		}
		kind, err := matchWord(a[0], []string{"execution", "command", "variable"}, "option", true)
		if err != nil {
			return "", err
		}
		a = a[1:]
		if sub == "info" {
			if len(a) != 1 {
				return "", wrongArgs("trace info " + kind + " name")
			}
			return in.traceInfo(kind, a[0])
		}
		if len(a) != 3 {
			return "", wrongArgs("trace " + sub + " " + kind + " name opList command")
		}
		words, err := SplitList(a[1])
		if err != nil {
			return "", err
		}
		ops, err := parseTraceOps(a[1], words, kind)
		if err != nil {
			return "", err
		}
		return "", in.traceChange(sub == "add", kind, a[0], ops, a[2])
	}
	return "", nil
}

// legacyTrace implements the Tcl 8.6 "trace variable", "trace vdelete" and
// "trace vinfo" forms, whose operations are letters from "rwua".
func (in *Interp) legacyTrace(sub string, a []string) (string, error) {
	if sub == "vinfo" {
		if len(a) != 1 {
			return "", wrongArgs("trace vinfo name")
		}
		return in.traceInfo("variable", a[0])
	}
	if len(a) != 3 {
		return "", wrongArgs("trace " + sub + " name ops command")
	}
	var ops []string
	for _, ch := range a[1] {
		switch ch {
		case 'r':
			ops = append(ops, "read")
		case 'w':
			ops = append(ops, "write")
		case 'u':
			ops = append(ops, "unset")
		case 'a':
			ops = append(ops, "array")
		default:
			ops = nil
		}
		if ops == nil {
			break
		}
	}
	if len(ops) == 0 {
		return "", errorf("bad operations %q: should be one or more of rwua", a[1])
	}
	return "", in.traceChange(sub == "variable", "variable", a[0], ops, a[2], true)
}

func (in *Interp) traceVar(name string, create bool) (*variable, string, string, bool, error) {
	n, idx, elem := splitVarName(name)
	v := in.lookup(n, create)
	return v, n, idx, elem, nil
}

func (in *Interp) traceChange(add bool, kind, name string, ops []string, cmd string, legacy ...bool) error {
	switch kind {
	case "variable":
		v, _, idx, elem, _ := in.traceVar(name, add)
		if v == nil {
			return errorf("can't %s trace on %q: no such variable", map[bool]string{true: "add", false: "remove"}[add], name)
		}
		list := &v.traces
		if elem {
			if add && !v.isArray && !v.defined {
				v.isArray, v.arr = true, map[string]string{}
			} else if !v.isArray {
				return errorf("can't trace %q: variable isn't array", name)
			}
			if v.elemTraces == nil {
				v.elemTraces = map[string][]*varTrace{}
			}
			l := v.elemTraces[idx]
			list = &l
			defer func() {
				if len(*list) == 0 {
					delete(v.elemTraces, idx)
				} else {
					v.elemTraces[idx] = *list
				}
			}()
		}
		opstr := canonOps(ops, traceOps)
		if add {
			if _, has := v.arr[idx]; elem && len(*list) == 0 && !has {
				// A new element trace makes the array change shape.
				v.searches = nil
			}
			*list = append([]*varTrace{{ops: opstr, cmd: cmd, legacy: len(legacy) > 0}}, *list...)
			return nil
		}
		for i, t := range *list {
			if t.cmd == cmd && t.ops == opstr {
				*list = append((*list)[:i:i], (*list)[i+1:]...)
				break
			}
		}
		return nil
	}
	return in.traceCmdChange(add, kind, name, ops, cmd)
}

func (in *Interp) traceInfo(kind, name string) (string, error) {
	switch kind {
	case "variable":
		v, _, idx, elem, _ := in.traceVar(name, false)
		if v == nil {
			return "", nil
		}
		var out []string
		l := v.traces
		if elem {
			l = v.elemTraces[idx]
		}
		for _, t := range l {
			if t.fn != nil {
				continue
			}
			ops := t.ops
			if t.legacy {
				ops = ""
				for _, o := range [...][2]string{{"read", "r"}, {"write", "w"}, {"unset", "u"}, {"array", "a"}} {
					if t.has(o[0]) {
						ops += o[1]
					}
				}
			}
			out = append(out, JoinList([]string{ops, t.cmd}))
		}
		return JoinList(out), nil
	}
	return in.traceCmdInfo(kind, name)
}

// Command and execution traces are added in tracecmd.go.
