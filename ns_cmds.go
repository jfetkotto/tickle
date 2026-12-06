package tickle

import (
	"sort"
	"strconv"
	"strings"
)

var nsSubcommands = []string{"children", "code", "current", "delete", "ensemble", "eval", "exists", "export",
	"forget", "import", "inscope", "origin", "parent", "path", "qualifiers", "tail", "unknown", "upvar", "which"}

func nsWrong(sub, usage string) error {
	if usage == "" {
		return wrongArgs("namespace " + sub)
	}
	return wrongArgs("namespace " + sub + " " + usage)
}

// nsNotFound is the error for a namespace name that does not resolve.
func (in *Interp) nsNotFound(name string) error {
	var e *Exception
	if strings.HasPrefix(name, "::") {
		e = errorf("namespace %q not found", name)
	} else {
		e = errorf("namespace %q not found in %q", name, in.cur.ns.name)
	}
	e.ErrorCode = "TCL LOOKUP NAMESPACE " + QuoteElement(name, false)
	return e
}

func (in *Interp) nsArg(name string) (*namespace, error) {
	if ns := in.findNS(name, false); ns != nil && !ns.dead {
		return ns, nil
	}
	return nil, in.nsNotFound(name)
}

// nsStrict resolves the qualifier of pattern only relative to base (or from
// the global namespace for a name that starts "::"), as TCL_NAMESPACE_ONLY
// does. It returns nil when a qualifier names no namespace.
func (in *Interp) nsStrict(base *namespace, pattern string) (*namespace, string) {
	qual, tail, q := splitQualified(pattern)
	if !q {
		return base, pattern
	}
	start := base
	if strings.HasPrefix(pattern, "::") {
		start = in.globalNS
	}
	ns := start.walk(nsSegments(qual), false)
	if ns == nil {
		return nil, tail
	}
	return ns, tail
}

func cmdNamespace(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgs("namespace subcommand ?arg ...?")
	}
	var sub string
	var hits []string
	for _, n := range nsSubcommands {
		if n == c.Args[1] {
			hits = []string{n}
			break
		}
		if c.Args[1] != "" && strings.HasPrefix(n, c.Args[1]) {
			hits = append(hits, n)
		}
	}
	if len(hits) != 1 {
		e := errorf("unknown or ambiguous subcommand %q: must be %s", c.Args[1], joinOr(nsSubcommands))
		e.ErrorCode = "TCL LOOKUP SUBCOMMAND " + QuoteElement(c.Args[1], false)
		return "", e
	}
	sub = hits[0]
	a := c.Args[2:]
	switch sub {
	case "eval":
		if len(a) < 2 {
			return "", nsWrong(sub, "name arg ?arg...?")
		}
		if a[0] == "" && in.cur.ns != in.globalNS {
			return "", errorf("can't create namespace %q: only global namespace can have empty name", "")
		}
		ns := in.findNS(a[0], false)
		if ns == nil || ns.dead {
			ns = in.findNS(a[0], true)
		}
		return in.evalInNS(ns, c, 3)
	case "current":
		if len(a) != 0 {
			return "", nsWrong(sub, "")
		}
		return in.cur.ns.name, nil
	case "parent":
		if len(a) > 1 {
			return "", nsWrong(sub, "?name?")
		}
		ns := in.cur.ns
		if len(a) > 0 {
			var err error
			if ns, err = in.nsArg(a[0]); err != nil {
				return "", err
			}
		}
		if ns.parent == nil {
			return "", nil
		}
		return ns.parent.name, nil
	case "children":
		if len(a) > 2 {
			return "", nsWrong(sub, "?name? ?pattern?")
		}
		ns := in.cur.ns
		if len(a) > 0 {
			var err error
			if ns, err = in.nsArg(a[0]); err != nil {
				return "", err
			}
		}
		pattern, have := "", len(a) == 2
		if have {
			pattern = a[1]
			if !strings.HasPrefix(pattern, "::") {
				pattern = strings.TrimSuffix(ns.name, "::") + "::" + pattern
			}
		}
		var out []string
		for _, ch := range ns.children {
			if !have || globMatch(pattern, ch.name, false) {
				out = append(out, ch.name)
			}
		}
		sort.Strings(out)
		return JoinList(out), nil
	case "exists":
		if len(a) != 1 {
			return "", nsWrong(sub, "name")
		}
		ns := in.findNS(a[0], false)
		return boolStr(ns != nil && !ns.dead && !ns.dying), nil
	case "delete":
		var targets []*namespace
		for _, n := range a {
			ns := in.findNS(n, false)
			if ns == nil || ns.dead {
				e := errorf("unknown namespace %q in namespace delete command", n)
				e.ErrorCode = "TCL LOOKUP NAMESPACE " + QuoteElement(n, false)
				return "", e
			}
			targets = append(targets, ns)
		}
		for i, n := range a {
			if ns := in.findNS(n, false); ns != nil {
				in.deleteNS(ns)
			} else {
				_ = targets[i]
			}
		}
		return "", nil
	case "qualifiers":
		if len(a) != 1 {
			return "", nsWrong(sub, "string")
		}
		s := a[0]
		i := len(s)
		for i--; i >= 0; i-- {
			if s[i] == ':' && i > 0 && s[i-1] == ':' {
				i -= 2
				for i >= 0 && s[i] == ':' {
					i--
				}
				break
			}
		}
		if i >= 0 {
			return s[:i+1], nil
		}
		return "", nil
	case "tail":
		if len(a) != 1 {
			return "", nsWrong(sub, "string")
		}
		s := a[0]
		i := len(s)
		for i--; i > 0; i-- {
			if s[i] == ':' && s[i-1] == ':' {
				i++
				break
			}
		}
		if i >= 0 {
			return s[i:], nil
		}
		return "", nil
	case "which":
		return in.nsWhich(c)
	case "origin":
		if len(a) != 1 {
			return "", nsWrong(sub, "name")
		}
		cmd, key, ok := in.findCmd(a[0])
		if !ok {
			e := errorf("invalid command name %q", a[0])
			e.ErrorCode = "TCL LOOKUP COMMAND " + QuoteElement(a[0], false)
			return "", e
		}
		if cmd.origin != "" {
			return "::" + in.realKey(cmd.origin), nil
		}
		return "::" + key, nil
	case "export":
		if len(a) == 0 {
			return JoinList(in.cur.ns.exports), nil
		}
		if a[0] == "-clear" {
			in.cur.ns.exports = nil
			a = a[1:]
		}
		for _, p := range a {
			ns, tail := in.nsStrict(in.cur.ns, p)
			if ns != in.cur.ns || tail != p {
				e := errorf("invalid export pattern %q: pattern can't specify a namespace", p)
				e.ErrorCode = "TCL EXPORT INVALID"
				return "", e
			}
			dup := false
			for _, q := range in.cur.ns.exports {
				if q == p {
					dup = true
				}
			}
			if !dup {
				in.cur.ns.exports = append(in.cur.ns.exports, p)
			}
		}
		return "", nil
	case "import":
		return in.nsImport(a)
	case "forget":
		for _, p := range a {
			if err := in.nsForget(p); err != nil {
				return "", err
			}
		}
		return "", nil
	case "path":
		if len(a) > 1 {
			return "", nsWrong(sub, "?pathList?")
		}
		if len(a) == 0 {
			var out []string
			for _, p := range in.cur.ns.path {
				if !p.dead {
					out = append(out, p.name)
				}
			}
			return JoinList(out), nil
		}
		l, err := SplitList(a[0])
		if err != nil {
			return "", err
		}
		var path []*namespace
		for _, n := range l {
			ns, err := in.nsArg(n)
			if err != nil {
				return "", err
			}
			path = append(path, ns)
		}
		in.cur.ns.path = path
		return "", nil
	case "code":
		if len(a) != 1 {
			return "", nsWrong(sub, "arg")
		}
		if len(a[0]) > 20 && strings.HasPrefix(a[0], "::namespace inscope ") {
			return a[0], nil
		}
		return JoinList([]string{"::namespace", "inscope", in.cur.ns.name, a[0]}), nil
	case "inscope":
		if len(a) < 2 {
			return "", nsWrong(sub, "name arg ?arg...?")
		}
		ns, err := in.nsArg(a[0])
		if err != nil {
			return "", err
		}
		script := a[1]
		if len(a) > 2 {
			script = concatArgs([]string{a[1], JoinList(a[2:])})
		}
		return in.runInNS(ns, c, script)
	case "unknown":
		if len(a) > 1 {
			return "", nsWrong(sub, "?script?")
		}
		ns := in.cur.ns
		if len(a) == 0 {
			if ns.unknown == nil && ns == in.globalNS {
				return "::unknown", nil
			}
			return JoinList(ns.unknown), nil
		}
		l, err := SplitList(a[0])
		if err != nil {
			return "", err
		}
		if len(l) == 0 {
			ns.unknown = nil
		} else {
			ns.unknown = l
		}
		return a[0], nil
	case "upvar":
		if len(a) < 1 || len(a)%2 == 0 {
			return "", nsWrong(sub, "ns ?otherVar myVar ...?")
		}
		ns, err := in.nsArg(a[0])
		if err != nil {
			return "", err
		}
		for i := 1; i+1 < len(a); i += 2 {
			if nm, idx, isElem := splitVarName(a[i]); isElem {
				in.cur.vars[a[i+1]] = &variable{linkArr: ns.lookupOrCreate(nm), linkKey: idx}
				continue
			}
			v := ns.lookupOrCreate(a[i])
			in.cur.vars[a[i+1]] = v
		}
		return "", nil
	case "ensemble":
		return in.nsEnsemble(c, a)
	}
	return "", nil
}

func (in *Interp) nsWhich(c *Call) (string, error) {
	a := c.Args[2:]
	if len(a) < 1 || len(a) > 2 {
		return "", nsWrong("which", "?-command? ?-variable? name")
	}
	kind := "-command"
	if len(a) == 2 {
		k, err := matchWord(a[0], []string{"-command", "-variable"}, "option", true)
		if err != nil {
			return "", nsWrong("which", "?-command? ?-variable? name")
		}
		kind = k
	}
	name := a[len(a)-1]
	if kind == "-variable" {
		m, tail := in.resolveVar(name, false)
		if m == nil || m[tail] == nil {
			return "", nil
		}
		qual, _, q := splitQualified(name)
		ns := in.cur.ns
		if !q && in.cur.nsFrame && ns != in.globalNS {
			if !varPresent(in.cur.vars[tail]) {
				ns = in.globalNS
			}
		}
		if q {
			if qual == "" || strings.HasPrefix(name, "::") {
				ns = in.globalNS.walk(nsSegments(qual), false)
			} else {
				ns = in.findNS(qual, false)
			}
		}
		if ns == nil {
			return "", nil
		}
		return strings.TrimSuffix(ns.name, "::") + "::" + tail, nil
	}
	cmd, key, ok := in.findCmd(name)
	if !ok {
		return "", nil
	}
	_ = cmd
	return "::" + key, nil
}

// deleteNS removes a namespace with its commands, variables and children.
// unsetNSVars runs the unset traces of the variables of ns and its children
// as the namespace is deleted, under their fully qualified names.
func (in *Interp) unsetNSVars(ns *namespace) {
	for _, v := range ns.vars {
		// Variables linked in from elsewhere are not the namespace's own.
		if v.home != nil && !(v.home.nsFrame && v.home.ns == ns) {
			continue
		}
		v.nsGone = true
	}
	var names []string
	for n, v := range ns.vars {
		if v.hasTraces() {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	for _, n := range names {
		v := ns.vars[n]
		delete(ns.vars, n)
		prefix := ns.name + "::"
		if ns.parent == nil {
			prefix = "::"
		}
		in.unsetAll(v, prefix+n)
	}
	var kids []string
	for k := range ns.children {
		kids = append(kids, k)
	}
	sort.Strings(kids)
	for _, k := range kids {
		in.unsetNSVars(ns.children[k])
	}
}

func (in *Interp) deleteNS(ns *namespace) {
	if o := ns.ooObj; o != nil && !o.dead && !o.dying && ns.parent != nil {
		// Deleting an object's namespace destroys the object.
		_ = in.ooDestroy(o, false)
		if ns.dead {
			return
		}
	}
	ns.dying = true
	in.unsetNSVars(ns)
	if ns.parent == nil {
		// The global namespace goes with everything in it.
		for _, ch := range ns.children {
			in.deleteNS(ch)
		}
		for k, cmd := range in.cmds {
			delete(in.cmds, k)
			in.fireCommandTraces(cmd, k, "", "delete")
		}
		for n := range ns.vars {
			delete(ns.vars, n)
		}
		return
	}
	var mark func(n *namespace)
	mark = func(n *namespace) {
		n.dead = true
		for _, ch := range n.children {
			mark(ch)
		}
	}
	mark(ns)
	prefix := ns.prefix()
	for k, cmd := range in.cmds {
		if strings.HasPrefix(k, prefix) || (cmd.ensemble != nil && cmd.ensemble.ns.dead) {
			if cur, ok := in.cmds[k]; !ok || cur != cmd {
				continue
			}
			if in.cur.ns == ns && len(cmd.ctraces) > 0 {
				// Deleting the namespace in use: the traces see the
				// command as already gone.
				delete(in.cmds, k)
				in.fireCommandTraces(cmd, k, "", "delete")
				if _, back := in.cmds[k]; !back {
					in.cmds[k] = cmd
				}
			} else {
				in.fireCommandTraces(cmd, k, "", "delete")
			}
			if cmd.onDelete != nil {
				cmd.onDelete()
			}
			if cur, ok := in.cmds[k]; ok && cur == cmd {
				delete(in.cmds, k)
			}
		}
	}
	segs := nsSegments(ns.name)
	delete(ns.parent.children, segs[len(segs)-1])
	in.dropDangling()
}

func (in *Interp) nsImport(a []string) (string, error) {
	force := false
	if len(a) == 0 {
		var out []string
		p := in.cur.ns.prefix()
		for k, cmd := range in.cmds {
			if cmd.origin != "" && strings.HasPrefix(k, p) && !strings.Contains(k[len(p):], "::") {
				out = append(out, k[len(p):])
			}
		}
		sort.Strings(out)
		return JoinList(out), nil
	}
	if a[0] == "-force" {
		force, a = true, a[1:]
	}
	for _, pat := range a {
		if pat == "" {
			e := errorf("empty import pattern")
			e.ErrorCode = "TCL IMPORT EMPTY"
			return "", e
		}
		src, tail := in.nsStrict(in.cur.ns, pat)
		if src == nil {
			e := errorf("unknown namespace in import pattern %q", pat)
			e.ErrorCode = "TCL LOOKUP NAMESPACE " + QuoteElement(pat, false)
			return "", e
		}
		if src == in.cur.ns {
			var e *Exception
			if pat == tail {
				e = errorf("no namespace specified in import pattern %q", pat)
				e.ErrorCode = "TCL IMPORT ORIGIN"
			} else {
				e = errorf("import pattern %q tries to import from namespace %q into itself", pat, nsTail(src))
				e.ErrorCode = "TCL IMPORT SELF"
			}
			return "", e
		}
		p := src.prefix()
		var keys []string
		for key := range in.cmds {
			if strings.HasPrefix(key, p) && !strings.Contains(key[len(p):], "::") {
				keys = append(keys, key)
			}
		}
		sort.Strings(keys)
		for _, key := range keys {
			cmd := in.cmds[key]
			name := key[len(p):]
			if !globMatch(tail, name, false) || !exported(src, name) {
				continue
			}
			dst := in.cur.ns.prefix() + name
			cp := &command{name: name, origin: key, link: cmd}
			old, exists := in.cmds[dst]
			if exists && !force {
				if old.origin != "" && in.realKey(dst) == in.realKey(key) {
					continue
				}
				e := errorf("can't import command %q: already exists", name)
				e.ErrorCode = "TCL IMPORT OVERWRITE"
				return "", e
			}
			if exists && cmd.origin != "" {
				for k, i := cmd.origin, 0; k != "" && i < 100; i++ {
					if k == dst {
						e := errorf("import pattern %q would create a loop containing command %q", pat, "::"+dst)
						e.ErrorCode = "TCL IMPORT LOOP"
						return "", e
					}
					next, ok := in.cmds[k]
					if !ok {
						break
					}
					k = next.origin
				}
			}
			in.cmds[dst] = cp
		}
	}
	return "", nil
}

func nsTail(ns *namespace) string {
	segs := nsSegments(ns.name)
	if len(segs) == 0 {
		return ""
	}
	return segs[len(segs)-1]
}

// realKey follows import links from key to the command they lead to.
func (in *Interp) realKey(key string) string {
	for i := 0; i < 100; i++ {
		c, ok := in.cmds[key]
		if !ok || c.origin == "" {
			return key
		}
		key = c.origin
	}
	return key
}

// followImport resolves an imported command to the command it links to.
func (in *Interp) followImport(cmd *command) *command {
	for i := 0; cmd != nil && cmd.origin != ""; i++ {
		if i > 100 {
			return nil
		}
		next := in.cmds[cmd.origin]
		if next == nil && cmd.dying {
			next = cmd.link
		}
		cmd = next
	}
	return cmd
}

// dropDangling deletes imported commands whose origin no longer exists.
func (in *Interp) dropDangling() {
	for changed := true; changed; {
		changed = false
		for k, c := range in.cmds {
			if c.origin != "" {
				if _, ok := in.cmds[c.origin]; !ok {
					// The traces run while the link still works, as in Tcl.
					c.dying = true
					in.fireCommandTraces(c, k, "", "delete")
					c.dying = false
					if cur, ok := in.cmds[k]; ok && cur == c {
						delete(in.cmds, k)
					}
					changed = true
				}
			}
		}
	}
}

func (in *Interp) nsForget(pat string) error {
	src, tail := in.nsStrict(in.cur.ns, pat)
	if src == nil {
		e := errorf("unknown namespace in namespace forget pattern %q", pat)
		e.ErrorCode = "TCL LOOKUP NAMESPACE " + QuoteElement(pat, false)
		return e
	}
	p := in.cur.ns.prefix()
	nsOf := func(key string) *namespace {
		q, _, _ := splitQualified(key)
		return in.globalNS.walk(nsSegments(q), false)
	}
	for key, cmd := range in.cmds {
		if cmd.origin == "" || !strings.HasPrefix(key, p) || strings.Contains(key[len(p):], "::") {
			continue
		}
		name := key[len(p):]
		if pat == tail {
			if !globMatch(tail, name, false) {
				continue
			}
		} else {
			real := in.realKey(key)
			use := real
			if nsOf(real) != src {
				if cmd.origin == real || nsOf(cmd.origin) != src {
					continue
				}
				use = cmd.origin
			}
			_, ot, _ := splitQualified(use)
			if !globMatch(tail, ot, false) {
				continue
			}
		}
		delete(in.cmds, key)
	}
	in.dropDangling()
	return nil
}

func exported(ns *namespace, name string) bool {
	for _, p := range ns.exports {
		if globMatch(p, name, false) {
			return true
		}
	}
	return false
}

func (in *Interp) runInNS(ns *namespace, c *Call, script string) (string, error) {
	f := &frame{vars: ns.vars, level: in.cur.level + 1, caller: in.cur, ns: ns, nsFrame: true, args: c.Args}
	saved := in.cur
	in.cur = f
	defer func() { in.cur = saved }()
	r, err := in.Eval(script)
	if e, ok := err.(*Exception); ok && e.Code == CodeError {
		addContext(err, "in namespace inscope %q script line %d", ns.name, e.Line)
	}
	return r, err
}

// ensembleDef is a namespace ensemble: a command whose subcommands are
// commands in a namespace, or are named by a map.
type ensembleDef struct {
	ns       *namespace
	key      string
	subcmds  []string
	params   []string
	mapKeys  []string
	mapVals  map[string]string
	unknown  []string
	prefix   bool
	subSet   bool
	paramSet bool
}

var ensCreateOpts = []string{"-command", "-map", "-parameters", "-prefixes", "-subcommands", "-unknown"}
var ensConfigOpts = []string{"-map", "-namespace", "-parameters", "-prefixes", "-subcommands", "-unknown"}

func (in *Interp) nsEnsemble(c *Call, a []string) (string, error) {
	if len(a) < 1 {
		return "", wrongArgs("namespace ensemble subcommand ?arg ...?")
	}
	sub, err := matchWord(a[0], []string{"configure", "create", "exists"}, "subcommand", true)
	if err != nil {
		return "", err
	}
	cur := in.cur.ns
	if cur.dead {
		e := errorf("tried to manipulate ensemble of deleted namespace")
		e.ErrorCode = "TCL ENSEMBLE DEAD"
		return "", e
	}
	switch sub {
	case "create":
		if len(a)%2 == 0 {
			return "", wrongArgs("namespace ensemble create ?option value ...?")
		}
		d := &ensembleDef{ns: cur, prefix: true}
		name := cur.name
		if i := strings.LastIndex(name, "::"); i >= 0 {
			name = name[i+2:]
		}
		base := cur.parent
		if base == nil {
			base = in.globalNS
		}
		for i := 1; i+1 < len(a); i += 2 {
			opt, err := matchWord(a[i], ensCreateOpts, "option", true)
			if err != nil {
				return "", err
			}
			if opt == "-command" {
				name, base = a[i+1], cur
				continue
			}
			if err := in.ensSet(d, opt, a[i+1]); err != nil {
				return "", err
			}
		}
		key, _ := in.keyIn(base, name)
		d.key = key
		in.cmds[key] = &command{name: name, ensemble: d, fn: func(in *Interp, c *Call) (string, error) { return in.ensembleCall(d, c) }}
		return "::" + key, nil
	case "exists":
		if len(a) != 2 {
			return "", wrongArgs("namespace ensemble exists cmdname")
		}
		cmd, _, ok := in.findCmd(a[1])
		if ok {
			cmd = in.followImport(cmd)
		}
		return boolStr(ok && cmd != nil && cmd.ensemble != nil), nil
	}
	// configure
	if len(a) < 2 || (len(a) != 3 && len(a)%2 == 1) {
		return "", wrongArgs("namespace ensemble configure cmdname ?-option value ...? ?arg ...?")
	}
	cmd, _, ok := in.findCmd(a[1])
	if !ok {
		e := errorf("unknown command %q", a[1])
		e.ErrorCode = "TCL LOOKUP COMMAND " + QuoteElement(a[1], false)
		return "", e
	}
	cmd = in.followImport(cmd)
	if cmd == nil || cmd.ensemble == nil {
		e := errorf("%q is not an ensemble command", a[1])
		e.ErrorCode = "TCL LOOKUP ENSEMBLE " + QuoteElement(a[1], false)
		return "", e
	}
	d := cmd.ensemble
	switch {
	case len(a) == 3:
		opt, err := matchWord(a[2], ensConfigOpts, "option", true)
		if err != nil {
			return "", err
		}
		return in.ensGet(d, opt), nil
	case len(a) == 2:
		var out []string
		for _, o := range ensConfigOpts {
			out = append(out, o, in.ensGet(d, o))
		}
		return JoinList(out), nil
	}
	nd := *d
	for i := 2; i+1 < len(a); i += 2 {
		opt, err := matchWord(a[i], ensConfigOpts, "option", true)
		if err != nil {
			return "", err
		}
		if opt == "-namespace" {
			e := errorf("option -namespace is read-only")
			e.ErrorCode = "TCL ENSEMBLE READ_ONLY"
			return "", e
		}
		if err := in.ensSet(&nd, opt, a[i+1]); err != nil {
			return "", err
		}
	}
	*d = nd
	return "", nil
}

// keyIn is the command table key for name, defined relative to base.
func (in *Interp) keyIn(base *namespace, name string) (string, *namespace) {
	if strings.HasPrefix(name, "::") {
		name = strings.TrimLeft(name, ":")
		base = in.globalNS
	}
	qual, _, q := splitQualified(name)
	key := base.prefix() + name
	if q {
		return key, base.walk(nsSegments(qual), true)
	}
	return key, base
}

func (in *Interp) ensGet(d *ensembleDef, opt string) string {
	switch opt {
	case "-map":
		var out []string
		for _, k := range d.mapKeys {
			out = append(out, k, d.mapVals[k])
		}
		return JoinList(out)
	case "-namespace":
		return d.ns.name
	case "-parameters":
		return JoinList(d.params)
	case "-prefixes":
		return boolStr(d.prefix)
	case "-subcommands":
		return JoinList(d.subcmds)
	case "-unknown":
		return JoinList(d.unknown)
	}
	return ""
}

func (in *Interp) ensSet(d *ensembleDef, opt, v string) error {
	switch opt {
	case "-subcommands", "-parameters", "-unknown":
		l, err := SplitList(v)
		if err != nil {
			return err
		}
		switch opt {
		case "-subcommands":
			d.subcmds = l
		case "-parameters":
			d.params = l
		default:
			d.unknown = l
		}
	case "-prefixes":
		b, ok := parseBool(v)
		if !ok {
			return badBool(v)
		}
		d.prefix = b
	case "-map":
		l, err := SplitList(v)
		if err != nil {
			return err
		}
		if len(l)%2 == 1 {
			e := errorf("missing value to go with key")
			e.ErrorCode = "TCL VALUE DICTIONARY"
			return e
		}
		d.mapKeys, d.mapVals = nil, map[string]string{}
		for i := 0; i < len(l); i += 2 {
			words, err := SplitList(l[i+1])
			if err != nil {
				return err
			}
			if len(words) < 1 {
				e := errorf("ensemble subcommand implementations must be non-empty lists")
				e.ErrorCode = "TCL ENSEMBLE EMPTY_TARGET"
				return e
			}
			if !strings.HasPrefix(words[0], "::") {
				q := d.ns.name
				if d.ns.parent != nil {
					q += "::"
				}
				words[0] = q + words[0]
			}
			if _, dup := d.mapVals[l[i]]; !dup {
				d.mapKeys = append(d.mapKeys, l[i])
			}
			d.mapVals[l[i]] = JoinList(words)
		}
	}
	return nil
}

// ensTable computes the subcommand names (sorted) and what each runs.
func (in *Interp) ensTable(d *ensembleDef) ([]string, map[string][]string) {
	tab := map[string][]string{}
	switch {
	case len(d.subcmds) > 0:
		for _, n := range d.subcmds {
			if _, ok := tab[n]; ok {
				continue
			}
			if v, ok := d.mapVals[n]; ok {
				tab[n], _ = SplitList(v)
			} else {
				tab[n] = []string{n}
			}
		}
	case len(d.mapKeys) > 0:
		for _, k := range d.mapKeys {
			tab[k], _ = SplitList(d.mapVals[k])
		}
	default:
		p := d.ns.prefix()
		q := d.ns.name
		if d.ns.parent != nil {
			q += "::"
		}
		for key := range in.cmds {
			if !strings.HasPrefix(key, p) || strings.Contains(key[len(p):], "::") {
				continue
			}
			name := key[len(p):]
			if exported(d.ns, name) {
				tab[name] = []string{q + name}
			}
		}
	}
	names := make([]string, 0, len(tab))
	for n := range tab {
		names = append(names, n)
	}
	sort.Strings(names)
	return names, tab
}

func (in *Interp) ensembleCall(d *ensembleDef, c *Call) (string, error) {
	args := c.Args
	reparsed := false
	for {
		subIdx := 1 + len(d.params)
		if len(args) < subIdx+1 {
			usage := "subcommand ?arg ...?"
			if len(d.params) > 0 {
				usage = JoinList(d.params) + " " + usage
			}
			return "", wrongArgs(args[0] + " " + usage)
		}
		if d.ns.dead {
			e := errorf("ensemble activated for deleted namespace")
			e.ErrorCode = "TCL ENSEMBLE DEAD"
			return "", e
		}
		sub := args[subIdx]
		names, tab := in.ensTable(d)
		var prefix []string
		found := false
		fullSub := sub
		if p, ok := tab[sub]; ok {
			prefix, found = p, true
		} else if d.prefix {
			full, n := "", 0
			for _, nm := range names {
				if strings.HasPrefix(nm, sub) {
					full = nm
					n++
				}
			}
			if n == 1 {
				prefix, found, fullSub = tab[full], true, full
			}
		}
		if !found {
			if len(d.unknown) > 0 && !reparsed {
				reparsed = true
				words := append(append([]string{}, d.unknown...), "::"+d.key)
				words = append(words, args[1:]...)
				r, err := in.Call(words...)
				if err != nil {
					if e, ok := err.(*Exception); ok && e.Code != CodeError {
						name := map[Code]string{CodeReturn: "return", CodeBreak: "break", CodeContinue: "continue"}[e.Code]
						if name == "" {
							name = strconv.Itoa(int(e.Code))
						}
						ne := errorf("unknown subcommand handler returned bad code: %s", name)
						ne.ErrorCode = "TCL ENSEMBLE UNKNOWN_RESULT"
						ne.addInfo("\n    result of ensemble unknown subcommand handler: " + JoinList(words))
						return "", ne
					}
					if e, ok := err.(*Exception); ok && e.Code == CodeError {
						addContext(e, "ensemble unknown subcommand handler")
					}
					return "", err
				}
				l, err := SplitList(r)
				if err != nil {
					if e, ok := err.(*Exception); ok {
						e.addInfo("\n    while parsing result of ensemble unknown subcommand handler")
					}
					return "", err
				}
				if len(l) > 0 {
					prefix = l
					found = true
				} else {
					continue
				}
			}
		}
		if !found {
			e := errorf("")
			e.ErrorCode = "TCL LOOKUP SUBCOMMAND " + QuoteElement(sub, false)
			switch len(names) {
			case 0:
				e.Value = "unknown subcommand \"" + sub + "\": namespace " + d.ns.name + " does not export any commands"
			default:
				word := "unknown"
				if d.prefix {
					word += " or ambiguous"
				}
				list := names[0]
				if len(names) > 1 {
					list = strings.Join(names[:len(names)-1], ", ") + ", or " + names[len(names)-1]
				}
				e.Value = word + " subcommand \"" + sub + "\": must be " + list
			}
			return "", e
		}
		words := append([]string{}, prefix...)
		words = append(words, args[1:subIdx]...)
		words = append(words, args[subIdx+1:]...)
		orig := append([]string(nil), words...)
		if !strings.HasPrefix(words[0], "::") && d.ns.prefix() != "" {
			if _, ok := in.cmds[d.ns.prefix()+words[0]]; ok {
				words[0] = "::" + d.ns.prefix() + words[0]
			}
		}
		nc := *c
		nc.Args = words
		r, err := in.invoke(&nc)
		if e, ok := err.(*Exception); ok && e.Code == CodeError && e.ErrorCode == "TCL WRONGARGS" {
			typed := append(append([]string(nil), args[:subIdx]...), fullSub)
			// A parameter that the inner ensemble matched by prefix shows in
			// its full form.
			const lead = "wrong # args: should be \""
			if toks, err := SplitList(strings.TrimSuffix(strings.TrimPrefix(e.Value, lead), "\"")); err == nil || len(toks) > 0 {
				for j := range d.params {
					wi := len(prefix) + j
					if wi < len(words) && wi < len(toks) && toks[wi] != words[wi] && strings.HasPrefix(toks[wi], words[wi]) {
						typed[1+j] = toks[wi]
					}
				}
			}
			rewriteWrongArgs(e, words, len(prefix)+len(d.params), JoinList(typed))
			_ = orig
		}
		return r, err
	}
}

// rewriteWrongArgs makes a "wrong # args" message from a command reached
// through an ensemble or alias name the words the user typed (repl) in place
// of the first inserted words of the call. A lambda's usage starts with
// "apply lambdaExpr", and the arguments the alias or map supplied are
// dropped from the parameter list that follows.
func rewriteWrongArgs(e *Exception, words []string, inserted int, repl string) {
	if inserted > len(words) {
		return
	}
	const lead = "wrong # args: should be \""
	if strings.HasPrefix(words[0], "::") && !strings.HasPrefix(e.Value, lead+words[0]) {
		words = append([]string{strings.TrimPrefix(words[0], "::")}, words[1:]...)
	}
	from := JoinList(words[:inserted])
	if strings.HasPrefix(e.Value, lead+from) {
		rest := e.Value[len(lead)+len(from):]
		if rest == "" || rest[0] == ' ' || rest[0] == '"' {
			e.Value = lead + repl + rest
			return
		}
	}
	if inserted >= 2 && strings.HasPrefix(e.Value, lead+JoinList(words[:1])+" ") {
		rest := e.Value[len(lead)+len(JoinList(words[:1])):]
		ok := true
		for i := 1; i < inserted; i++ {
			j := strings.IndexAny(rest[1:], " \"")
			if !strings.HasPrefix(rest, " ") || j < 0 {
				ok = false
				break
			}
			rest = rest[1+j:]
		}
		if ok {
			e.Value = lead + repl + rest
			return
		}
	}
	if inserted >= 2 && (words[0] == "apply" || words[0] == "::apply") {
		label := words[0] + " lambdaExpr"
		if strings.HasPrefix(e.Value, lead+label) {
			rest := e.Value[len(lead)+len(label):]
			for i := 2; i < inserted && strings.HasPrefix(rest, " "); i++ {
				j := strings.IndexAny(rest[1:], " \"")
				if j < 0 {
					break
				}
				rest = rest[1+j:]
			}
			e.Value = lead + repl + rest
		}
	}
}
