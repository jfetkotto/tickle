package tcl

import (
	"sort"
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
	path     []string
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
	var out []string
	for _, s := range strings.Split(q, "::") {
		if s != "" {
			out = append(out, s)
		}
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
	if ns := in.globalNS.walk(segs, false); ns != nil {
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
		return in.cur.vars, name
	}
	var ns *namespace
	if qual == "" {
		ns = in.globalNS
	} else {
		ns = in.findNS(qual, create)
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
	if c, ok := in.cmds[name]; ok {
		return c, name, true
	}
	// Namespaces on the current namespace's path are searched last.
	for _, p := range in.cur.ns.path {
		if pn := in.findNS(p, false); pn != nil {
			if c, ok := in.cmds[pn.prefix()+name]; ok {
				return c, pn.prefix() + name, true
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

func cmdNamespace(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgs("namespace subcommand ?arg ...?")
	}
	sub, a := c.Args[1], c.Args[2:]
	switch sub {
	case "eval":
		if len(a) < 2 {
			return "", wrongArgs("namespace eval name arg ?arg...?")
		}
		ns := in.findNS(a[0], true)
		return in.evalInNS(ns, c, 3)
	case "current":
		return in.cur.ns.name, nil
	case "parent":
		ns := in.cur.ns
		if len(a) > 0 {
			ns = in.findNS(a[0], false)
			if ns == nil {
				return "", errorf("namespace %q not found", a[0])
			}
		}
		if ns.parent == nil {
			return "", nil
		}
		return ns.parent.name, nil
	case "children":
		ns := in.cur.ns
		if len(a) > 0 {
			ns = in.findNS(a[0], false)
			if ns == nil {
				return "", errorf("namespace %q not found", a[0])
			}
		}
		var out []string
		for _, ch := range ns.children {
			if len(a) < 2 || globMatch(a[1], ch.name, false) {
				out = append(out, ch.name)
			}
		}
		sort.Strings(out)
		return JoinList(out), nil
	case "exists":
		if len(a) != 1 {
			return "", wrongArgs("namespace exists name")
		}
		return boolStr(in.findNS(a[0], false) != nil), nil
	case "delete":
		for _, n := range a {
			ns := in.findNS(n, false)
			if ns == nil {
				return "", errorf("unknown namespace %q in namespace delete command", n)
			}
			in.deleteNS(ns)
		}
		return "", nil
	case "qualifiers":
		if len(a) != 1 {
			return "", wrongArgs("namespace qualifiers string")
		}
		q, _, _ := splitQualified(a[0])
		return q, nil
	case "tail":
		if len(a) != 1 {
			return "", wrongArgs("namespace tail string")
		}
		_, t, _ := splitQualified(a[0])
		return t, nil
	case "which":
		return in.nsWhich(a)
	case "origin":
		if len(a) != 1 {
			return "", wrongArgs("namespace origin name")
		}
		cmd, key, ok := in.findCmd(a[0])
		if !ok {
			return "", errorf("invalid command name %q", a[0])
		}
		if cmd.origin != "" {
			return "::" + cmd.origin, nil
		}
		return "::" + key, nil
	case "export":
		clear := false
		if len(a) > 0 && a[0] == "-clear" {
			clear, a = true, a[1:]
		}
		if clear {
			in.cur.ns.exports = nil
		}
		in.cur.ns.exports = append(in.cur.ns.exports, a...)
		return "", nil
	case "import":
		return in.nsImport(a)
	case "forget":
		return "", nil
	case "path":
		if len(a) == 0 {
			return JoinList(in.cur.ns.path), nil
		}
		l, err := SplitList(a[0])
		if err != nil {
			return "", err
		}
		in.cur.ns.path = l
		return "", nil
	case "code":
		if len(a) != 1 {
			return "", wrongArgs("namespace code arg")
		}
		return "::namespace inscope " + in.cur.ns.name + " " + QuoteElement(a[0], false), nil
	case "inscope":
		if len(a) < 2 {
			return "", wrongArgs("namespace inscope name arg ?arg...?")
		}
		ns := in.findNS(a[0], false)
		if ns == nil {
			return "", errorf("namespace %q not found", a[0])
		}
		cmd := JoinList(a[1:])
		return in.runInNS(ns, cmd)
	case "upvar":
		if len(a) < 3 || len(a)%2 == 0 {
			return "", wrongArgs("namespace upvar ns ?otherVar myVar ...?")
		}
		ns := in.findNS(a[0], true)
		for i := 1; i+1 < len(a); i += 2 {
			v := ns.vars[a[i]]
			if v == nil {
				v = &variable{}
				ns.vars[a[i]] = v
			}
			in.cur.vars[a[i+1]] = v
		}
		return "", nil
	}
	return "", errorf("unknown or ambiguous subcommand %q: must be children, code, current, delete, ensemble, eval, exists, export, forget, import, inscope, origin, parent, path, qualifiers, tail, unknown, upvar, or which", sub)
}

func (in *Interp) nsWhich(a []string) (string, error) {
	kind := "-command"
	if len(a) > 0 && strings.HasPrefix(a[0], "-") {
		kind, a = a[0], a[1:]
	}
	if len(a) != 1 {
		return "", wrongArgs("namespace which ?-command? ?-variable? name")
	}
	if kind == "-variable" {
		m, tail := in.resolveVar(a[0], false)
		if m == nil || m[tail] == nil {
			return "", nil
		}
		qual, _, q := splitQualified(a[0])
		if q && qual != "" {
			ns := in.findNS(qual, false)
			return strings.TrimSuffix(ns.name, "::") + "::" + tail, nil
		}
		return strings.TrimSuffix(in.cur.ns.name, "::") + "::" + tail, nil
	}
	cmd, key, ok := in.findCmd(a[0])
	if !ok {
		return "", nil
	}
	if cmd.origin != "" {
		return "::" + cmd.origin, nil
	}
	return "::" + key, nil
}

func (in *Interp) deleteNS(ns *namespace) {
	if ns.parent == nil {
		return
	}
	prefix := ns.prefix()
	for k := range in.cmds {
		if strings.HasPrefix(k, prefix) {
			delete(in.cmds, k)
		}
	}
	segs := nsSegments(ns.name)
	delete(ns.parent.children, segs[len(segs)-1])
}

func (in *Interp) nsImport(a []string) (string, error) {
	force := false
	if len(a) > 0 && a[0] == "-force" {
		force, a = true, a[1:]
	}
	for _, pat := range a {
		qual, tail, q := splitQualified(pat)
		if !q {
			return "", errorf("empty import pattern")
		}
		var src *namespace
		if qual == "" {
			src = in.globalNS
		} else {
			src = in.findNS(qual, false)
		}
		if src == nil {
			continue
		}
		for key, cmd := range in.cmds {
			p := src.prefix()
			if !strings.HasPrefix(key, p) || strings.Contains(key[len(p):], "::") {
				continue
			}
			name := key[len(p):]
			if !globMatch(tail, name, false) || !exported(src, name) {
				continue
			}
			dst := in.cur.ns.prefix() + name
			cp := *cmd
			cp.origin = key
			if cmd.origin != "" {
				cp.origin = cmd.origin
			}
			if old, exists := in.cmds[dst]; exists && !force && old.origin != cp.origin {
				return "", errorf("can't import command %q: already exists", name)
			}
			in.cmds[dst] = &cp
		}
	}
	return "", nil
}

func exported(ns *namespace, name string) bool {
	for _, p := range ns.exports {
		if globMatch(p, name, false) {
			return true
		}
	}
	return false
}

// evalInNS runs the script made from argument i onward of c with ns as the
// current namespace, in a frame whose variables are the namespace's.
func (in *Interp) evalInNS(ns *namespace, c *Call, i int) (string, error) {
	f := &frame{vars: ns.vars, level: in.cur.level + 1, caller: in.cur, ns: ns, nsFrame: true, args: c.Args}
	saved := in.cur
	in.cur = f
	defer func() { in.cur = saved }()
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

func (in *Interp) runInNS(ns *namespace, script string) (string, error) {
	f := &frame{vars: ns.vars, level: in.cur.level + 1, caller: in.cur, ns: ns, nsFrame: true}
	saved := in.cur
	in.cur = f
	defer func() { in.cur = saved }()
	return in.Eval(script)
}

// cmdVariable implements "variable name ?value? ...".
func cmdVariable(in *Interp, c *Call) (string, error) {
	a := c.Args[1:]
	if len(a) == 0 {
		return "", wrongArgs("variable ?name value...? name ?value?")
	}
	for i := 0; i < len(a); i += 2 {
		name := a[i]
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
		if i+1 < len(a) {
			if v.isArray {
				return "", errorf("can't set %q: variable is array", name)
			}
			v.val, v.defined = a[i+1], true
		}
		if !in.cur.nsFrame && in.cur != in.global {
			in.cur.vars[tail] = v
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
