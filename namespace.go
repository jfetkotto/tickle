package tickle

import (
	"strings"
)

// namespace is a Tcl namespace: its own variables and a place commands are
// named under. Commands live in Interp.cmds under their qualified name
// without the leading "::", so "::a::b::p" is stored as "a::b::p".
type namespace struct {
	name     string // "::" for the global namespace, else "::a::b"
	parent   *namespace
	children map[string]*namespace
	vars     map[string]*variable
	exports  []string
	path     []*namespace
	unknown  []string
	dead     bool
	dying    bool      // being deleted
	ooObj    *ooObject // the object this is the namespace of
}

func newNamespace(name string, parent *namespace) *namespace {
	return &namespace{name: name, parent: parent, children: map[string]*namespace{}, vars: map[string]*variable{}}
}

// prefix is what is put before a command name to qualify it in this namespace.
func (ns *namespace) prefix() string {
	if ns.parent == nil {
		return ""
	}
	return strings.TrimPrefix(ns.name, "::") + "::"
}

// splitQualified splits "a::b::c" into its qualifier "a::b" and tail "c". A
// name with no "::" has no qualifier. Names are read like Tcl: any run of two
// or more colons separates, and a leading "::" makes the name absolute.
func splitQualified(name string) (qual, tail string, qualified bool) {
	i := strings.LastIndex(name, "::")
	if i < 0 {
		return "", name, false
	}
	j := i
	for j > 0 && name[j-1] == ':' {
		j--
	}
	return name[:j], name[i+2:], true
}

func nsSegments(q string) []string {
	// Leading colons are skipped, then segments are separated by runs of two
	// or more colons; a trailing run is ignored.
	var out []string
	i := 0
	if strings.HasPrefix(q, "::") {
		for i < len(q) && q[i] == ':' {
			i++
		}
	}
	start := i
	for i < len(q) {
		if q[i] == ':' && i+1 < len(q) && q[i+1] == ':' {
			if i > start {
				out = append(out, q[start:i])
			}
			for i < len(q) && q[i] == ':' {
				i++
			}
			start = i
			continue
		}
		i++
	}
	if start < len(q) {
		out = append(out, q[start:])
	}
	return out
}

// walk follows segments from ns, creating missing namespaces when create is
// set and returning nil otherwise.
func (ns *namespace) walk(segs []string, create bool) *namespace {
	cur := ns
	for _, s := range segs {
		next := cur.children[s]
		if next == nil {
			if !create {
				return nil
			}
			name := cur.name + "::" + s
			if cur.parent == nil {
				name = "::" + s
			}
			next = newNamespace(name, cur)
			cur.children[s] = next
		}
		cur = next
	}
	return cur
}

// findNS resolves a namespace name. A name starting "::" is absolute;
// otherwise it is tried relative to the current namespace and then globally.
func (in *Interp) findNS(name string, create bool) *namespace {
	segs := nsSegments(name)
	if strings.HasPrefix(name, "::") {
		return in.globalNS.walk(segs, create)
	}
	if ns := in.cur.ns.walk(segs, false); ns != nil {
		return ns
	}
	if create {
		return in.cur.ns.walk(segs, true)
	}
	return nil
}

// resolveVar maps a variable name to the table holding it and its tail. An
// unqualified name is in the current frame; a qualified one in a namespace.
func (in *Interp) resolveVar(name string, create bool) (map[string]*variable, string) {
	qual, tail, q := splitQualified(name)
	if !q {
		// Tcl 8.6: in a namespace-level frame, an unqualified name that is
		// not a variable of the namespace falls back to a global one.
		if in.cur.nsFrame && in.cur.ns != in.globalNS {
			if !varPresent(in.cur.vars[name]) {
				if varPresent(in.globalNS.vars[name]) {
					return in.globalNS.vars, name
				}
			}
		}
		return in.cur.vars, name
	}
	var ns *namespace
	if qual == "" {
		ns = in.globalNS
	} else {
		ns = in.findNS(qual, false)
		if !strings.HasPrefix(qual, "::") && (ns == nil || !varPresent(ns.vars[tail])) {
			// A relative qualified name that finds nothing is tried again
			// from the global namespace.
			if g := in.globalNS.walk(nsSegments(qual), false); g != nil && (ns == nil || varPresent(g.vars[tail])) {
				ns = g
			}
		}
	}
	if ns == nil {
		return nil, tail
	}
	return ns.vars, tail
}

// findCmd resolves a command name the way Tcl does: a qualified name relative
// to the current namespace then globally, an unqualified one in the current
// namespace then in the global one.
func (in *Interp) findCmd(name string) (*command, string, bool) {
	if strings.HasPrefix(name, "::") {
		key := strings.TrimLeft(name, ":")
		c, ok := in.cmds[key]
		return c, key, ok
	}
	if p := in.cur.ns.prefix(); p != "" {
		if c, ok := in.cmds[p+name]; ok {
			return c, p + name, true
		}
	}
	// Then the namespaces on the path, then the global namespace.
	for _, pn := range in.cur.ns.path {
		if pn.dead {
			continue // a namespace being deleted is skipped on the path
		}
		if c, ok := in.cmds[pn.prefix()+name]; ok {
			return c, pn.prefix() + name, true
		}
	}
	if c, ok := in.cmds[name]; ok {
		return c, name, true
	}
	// A qualified name is also tried relative to the path namespaces.
	if _, _, q := splitQualified(name); q {
		for _, pn := range in.cur.ns.path {
			if !pn.dead {
				if c, ok := in.cmds[pn.prefix()+name]; ok {
					return c, pn.prefix() + name, true
				}
			}
		}
	}
	return nil, name, false
}

// defineKey is the key a new command called name gets, and its namespace.
func (in *Interp) defineKey(name string) (string, *namespace) {
	if strings.HasPrefix(name, "::") {
		name = strings.TrimLeft(name, ":")
		qual, _, q := splitQualified(name)
		if !q {
			return name, in.globalNS
		}
		return name, in.globalNS.walk(nsSegments(qual), true)
	}
	qual, _, q := splitQualified(name)
	base := in.cur.ns
	key := base.prefix() + name
	if q {
		return key, base.walk(nsSegments(qual), true)
	}
	return key, base
}

// evalInNS runs the script made from argument i onward of c with ns as the
// current namespace, in a frame whose variables are the namespace's.
func (in *Interp) evalInNS(ns *namespace, c *Call, i int) (string, error) {
	f := &frame{vars: ns.vars, level: in.cur.level + 1, caller: in.cur, ns: ns, nsFrame: true, args: c.Args}
	saved := in.cur
	in.cur = f
	sf, sp, sl := in.execFrame, in.execProc, in.execLambda
	in.execFrame, in.execProc, in.execLambda = f, nil, ""
	defer func() { in.cur = saved; in.execFrame, in.execProc, in.execLambda = sf, sp, sl }()
	var r string
	var err error
	if i == len(c.Args)-1 {
		r, err = in.evalBody(c, i)
	} else {
		r, err = in.Eval(concatArgs(c.Args[i:]))
	}
	if e, ok := err.(*Exception); ok && e.Code == CodeError && c.Args[1] == "eval" {
		addContext(err, "in namespace eval %q script line %d", ns.name, e.Line)
	}
	return r, err
}

// cmdVariable implements "variable name ?value? ...".
func cmdVariable(in *Interp, c *Call) (string, error) {
	a := c.Args[1:]
	for i := 0; i < len(a); i += 2 {
		name := a[i]
		if _, _, elem := splitVarName(name); elem {
			return "", errorf("can't define %q: name refers to an element in an array", name)
		}
		m, tail := in.resolveVar(name, true)
		if m == nil {
			return "", errorf("can't define %q: parent namespace doesn't exist", name)
		}
		if _, _, q := splitQualified(name); !q {
			m, tail = in.cur.ns.vars, name
		}
		v := m[tail]
		if v == nil {
			v = &variable{}
			m[tail] = v
		}
		v.declared = true
		if i+1 < len(a) {
			if v.isArray {
				return "", errorf("can't set %q: variable is array", name)
			}
			v.val, v.defined = a[i+1], true
		}
		if !in.cur.nsFrame && in.cur != in.global {
			in.cur.vars[tail] = v
			in.cur.markLink(tail)
		}
	}
	return "", nil
}

// lookupOrCreate finds or creates a variable by qualified name under ns.
func (ns *namespace) lookupOrCreate(name string) *variable {
	qual, tail, q := splitQualified(name)
	target := ns
	if q {
		target = ns.walk(nsSegments(qual), true)
	}
	v := target.vars[tail]
	if v == nil {
		v = &variable{}
		target.vars[tail] = v
	}
	return v
}

// findCmdIn looks a command up as if the current frame were in namespace ns.
func (in *Interp) findCmdIn(ns *namespace, name string) (*command, string, bool) {
	saved := in.cur.ns
	in.cur.ns = ns
	defer func() { in.cur.ns = saved }()
	return in.findCmd(name)
}

// defCommand looks name up among the definition commands for d: those of
// the definition namespaces of the classes of the object being defined, then
// oo::define or oo::objdefine themselves.
func (in *Interp) defCommand(d *ooDef, name string, abbrev bool) (*command, bool) {
	var spaces []*namespace
	for _, c := range d.obj.classChainOf() {
		if d.object && c.defInst != nil {
			spaces = append(spaces, c.defInst)
		} else if !d.object && c.defClass != nil {
			spaces = append(spaces, c.defClass)
		}
	}
	for _, ns := range spaces {
		if c, ok := in.cmds[ns.prefix()+name]; ok {
			return c, true
		}
	}
	for _, ns := range spaces {
		if !abbrev {
			continue
		}
		var cand *command
		n := 0
		pre := ns.prefix()
		for k, v := range in.cmds {
			if strings.HasPrefix(k, pre+name) && !strings.Contains(k[len(pre):], "::") {
				cand, n = v, n+1
			}
		}
		if n == 1 {
			return cand, true
		}
	}
	return nil, false
}

// varPresent reports whether a namespace variable entry stands for a variable
// that exists or was declared, as opposed to the husk an unset leaves behind.
func varPresent(v *variable) bool {
	return v != nil && (v.defined || v.isArray || v.declared || v.linkArr != nil || v.nlinks > 0 || v.hasTraces())
}
