package tickle

import (
	"sort"
	"strconv"
	"strings"
)

// TclOO: classes and objects. Objects are commands; methods run as
// procedures in the object's namespace with the declared variables linked.

type ooMethod struct {
	name    string
	proc    *procDef
	forward []string
	builtin func(in *Interp, cc *ooCall, args []string) (string, error)
	public  bool
	private bool
	// placeholder is a visibility setting for a method not defined (yet).
	placeholder bool
	filterDecl  *ooClass // for a filter step: the class that declared it
	orig        *ooMethod
	owner       *ooClass  // declaring class, nil for an object method
	ownerO      *ooObject // declaring object for an object method
	kind        string    // "method", "constructor", "destructor", "filter"
}

type ooClass struct {
	obj       *ooObject
	supers    []*ooClass
	subs      []*ooClass
	methods   map[string]*ooMethod
	ctor      *ooMethod
	dtor      *ooMethod
	vars      []string
	helpers   []*command // the my and myclass commands, wherever renamed
	privVars  []string
	mixins    []*ooClass
	mixinOf   []*ooClass
	mixinObjs []*ooObject // objects with this class as a mixin
	defClass  *namespace  // definition namespaces (TIP 524)
	defInst   *namespace
	slot      bool
	filters   []string
	instances []*ooObject
}

type ooObject struct {
	name     string // qualified command name with leading ::
	key      string // key in Interp.cmds
	ns       *namespace
	class    *ooClass
	cls      *ooClass // set when the object is itself a class
	methods  map[string]*ooMethod
	mixins   []*ooClass
	filters  []string
	vars     []string
	privVars []string
	helpers  []*command // the my and myclass commands, wherever renamed
	dead     bool
	dying    bool
	id       int // creation order
	cmd      *command
}

// ooCall is one method call in progress: the chain of implementations and the
// one that is running.
type ooCall struct {
	obj      *ooObject
	chain    []*ooMethod
	idx      int
	name     string
	nfilters int
	caller   *ooCall
	label    string
	typed    string   // the object name as the caller wrote it
	pub      bool     // called from outside the object
	unknown  bool     // running the unknown method for name
	viaAlias []string // for a constructor reached by next through an alias
	words    []string // the words error messages start with, if not the call's
}

type ooState struct {
	next    int
	object  *ooClass
	class   *ooClass
	helpers *namespace
	slot    *ooClass
	ids     int
	defNS   *namespace
	objNS   *namespace
	def     []*ooDef
	byKey   map[string]*ooObject
}

type ooDef struct {
	obj     *ooObject
	cls     *ooClass // nil for objdefine
	object  bool
	prefix  string     // the command words an error message starts with
	priv    bool       // inside a "private" block
	ns      *namespace // the namespace oo::define was called from
	selfDef bool       // made by "self" in a class definition
}

func (d *ooDef) wrong(usage string) error { return wrongArgs(d.prefix + usage) }

func (in *Interp) ooState() *ooState { return in.oo }

func ooErr(code string, format string, args ...any) *Exception {
	e := errorf(format, args...)
	e.ErrorCode = code
	return e
}

func (cc *ooCall) disp() string {
	if cc.typed != "" {
		return cc.typed
	}
	return cc.obj.name
}

func (o *ooObject) classChainOf() []*ooClass {
	if o.class == nil {
		return nil
	}
	return expandClass(o.class)
}

// expandClass is the class followed by its mixins and superclasses, with each
// class once, at its last position.
func expandClass(c *ooClass) []*ooClass {
	var raw []*ooClass
	var walk func(c *ooClass)
	walk = func(c *ooClass) {
		for _, m := range c.mixins {
			walk(m)
		}
		raw = append(raw, c)
		for _, s := range c.supers {
			walk(s)
		}
	}
	walk(c)
	seen := map[*ooClass]bool{}
	var rev []*ooClass
	for i := len(raw) - 1; i >= 0; i-- {
		if !seen[raw[i]] {
			seen[raw[i]] = true
			rev = append(rev, raw[i])
		}
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev
}

// ooFilter is a filter name and where it was declared (nil for the object).
type ooFilter struct {
	name string
	decl *ooClass
}

func (o *ooObject) allFilters() []ooFilter {
	var out []ooFilter
	add := func(c *ooClass) {
		for _, n := range c.filters {
			out = append(out, ooFilter{n, c})
		}
	}
	for _, m := range o.mixins {
		for _, c := range expandClass(m) {
			add(c)
		}
	}
	for _, n := range o.filters {
		out = append(out, ooFilter{n, nil})
	}
	for _, c := range o.classChainOf() {
		add(c)
	}
	return out
}

// methodChain lists the implementations of a method in call order.
func (o *ooObject) methodChain(name string) []*ooMethod {
	var out []*ooMethod
	ok := func(mm *ooMethod) bool { return mm != nil && !mm.placeholder && !mm.private }
	for _, m := range o.mixins {
		for _, c := range expandClass(m) {
			if mm := c.methods[name]; ok(mm) {
				out = append(out, mm)
			}
		}
	}
	own := o.methods[name]
	done := false
	for _, c := range o.classChainOf() {
		if c == o.class && !done {
			// The object's own method comes before its class, but after
			// the mixins of that class.
			done = true
			if ok(own) {
				out = append(out, own)
			}
		}
		if mm := c.methods[name]; ok(mm) {
			out = append(out, mm)
		}
	}
	if !done && ok(own) {
		out = append(out, own)
	}
	if len(o.mixins) == 0 {
		return out
	}
	// An implementation reached twice runs at its last position.
	seen := map[*ooMethod]bool{}
	var rev []*ooMethod
	for i := len(out) - 1; i >= 0; i-- {
		if !seen[out[i]] {
			seen[out[i]] = true
			rev = append(rev, out[i])
		}
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev
}

// publicMethods names the methods that can be called from outside.
func (o *ooObject) methodNames(all, private bool) []string {
	seen := map[string]bool{}
	hide := map[string]bool{}
	consider := func(ms map[string]*ooMethod) {
		for n, m := range ms {
			if m.placeholder {
				continue
			}
			if hide[n] || seen[n] {
				continue
			}
			if m.private && !private {
				hide[n] = true
				continue
			}
			if !m.public && !m.private && !all {
				hide[n] = true
				continue
			}
			seen[n] = true
		}
	}
	for _, m := range o.mixins {
		for _, c := range expandClass(m) {
			consider(c.methods)
		}
	}
	consider(o.methods)
	for _, c := range o.classChainOf() {
		consider(c.methods)
	}
	var out []string
	for n := range seen {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func (in *Interp) qualifyCmd(name string) (key, full string) {
	if strings.HasPrefix(name, "::") {
		key = strings.TrimLeft(name, ":")
	} else {
		key = in.cur.ns.prefix() + name
	}
	return key, "::" + key
}

func (in *Interp) newOONamespace(nsName string) *namespace {
	segs := nsSegments(nsName)
	ns := in.globalNS.walk(segs, true)
	ns.path = []*namespace{in.oo.helpers}
	return ns
}

// ooCreateObject makes an object of cls named name. extraNS names its
// namespace when given.
func (in *Interp) ooCreateObject(cls *ooClass, name, nsName string) (*ooObject, error) {
	if name == "" {
		return nil, ooErr("TCL OO EMPTY_NAME", "object name must not be empty")
	}
	key, full := in.qualifyCmd(name)
	if _, ok := in.cmds[key]; ok {
		return nil, ooErr("TCL OO OVERWRITE_OBJECT", "can't create object %q: command already exists with that name", name)
	}
	st := in.oo
	if nsName == "" {
		st.next++
		nsName = "::oo::Obj" + strconv.Itoa(st.next)
	} else if _, ok := in.findNSExact(nsName); ok {
		return nil, ooErr("TCL OO NAMESPACE_IN_USE", "can't create namespace %q: already exists", nsName)
	}
	st.ids++
	o := &ooObject{name: full, key: key, class: cls, methods: map[string]*ooMethod{}, id: st.ids}
	o.ns = in.newOONamespace(nsName)
	o.ns.ooObj = o
	cmd := &command{name: key, ooObj: o, ooKind: "object"}
	cmd.fn = func(in *Interp, c *Call) (string, error) { return in.ooInvoke(o, c, true) }
	cmd.onDelete = func() {
		if cc := in.curOOCall(); o.dying && !o.dead && cc != nil && cc.obj == o && cc.name == "<destructor>" {
			// The command went while the destructor ran: the object's
			// variables go with its namespace.
			for _, v := range o.ns.vars {
				v.val, v.defined, v.isArray, v.arr = "", false, false, nil
			}
		}
		in.ooDestroy(o, false)
	}
	o.cmd = cmd
	in.cmds[key] = cmd
	my := &command{name: o.ns.prefix() + "my", ooObj: o, ooKind: "privateObject"}
	my.fn = func(in *Interp, c *Call) (string, error) { return in.ooInvoke(o, c, false) }
	in.cmds[o.ns.prefix()+"my"] = my
	o.helpers = append(o.helpers, my)
	mc := &command{name: o.ns.prefix() + "myclass", ooObj: o, ooKind: "privateClass"}
	mc.fn = func(in *Interp, c *Call) (string, error) {
		if o.class == nil || o.class.obj == nil {
			return "", ooErr("TCL OO MONKEY_BUSINESS", "object has no class")
		}
		return in.ooInvoke(o.class.obj, c, false)
	}
	in.cmds[o.ns.prefix()+"myclass"] = mc
	o.helpers = append(o.helpers, mc)
	if cls != nil {
		cls.instances = append(cls.instances, o)
	}
	return o, nil
}

func (in *Interp) findNSExact(name string) (*namespace, bool) {
	ns := in.globalNS.walk(nsSegments(name), false)
	return ns, ns != nil
}

// ooDestroy destroys the object: its destructors, command and namespace.
func (in *Interp) ooDestroy(o *ooObject, viaMethod bool) error {
	if o.dead || o.dying {
		return nil
	}
	o.dying = true
	var first error
	if o.class != nil {
		var chain []*ooMethod
		for _, c := range o.classChainOf() {
			if c.dtor != nil {
				chain = append(chain, c.dtor)
			}
		}
		for _, m := range o.mixins {
			for _, c := range expandClass(m) {
				if c.dtor != nil {
					chain = append([]*ooMethod{c.dtor}, chain...)
				}
			}
		}
		if len(chain) > 0 {
			cc := &ooCall{obj: o, chain: chain, name: "<destructor>"}
			_, err := in.ooRun(cc, nil)
			if err != nil {
				first = err
			}
		}
	}
	o.dead = true
	if o.cls != nil {
		for _, sub := range append([]*ooClass(nil), o.cls.subs...) {
			_ = in.ooDestroy(sub.obj, false)
		}
		for _, inst := range append([]*ooObject(nil), o.cls.instances...) {
			if inst != o {
				_ = in.ooDestroy(inst, false)
			}
		}
		for _, m := range append([]*ooClass(nil), o.cls.mixinOf...) {
			_ = in.ooDestroy(m.obj, false)
		}
		for _, m := range append([]*ooObject(nil), o.cls.mixinObjs...) {
			_ = in.ooDestroy(m, false)
		}
		for _, s := range o.cls.supers {
			s.subs = removeClass(s.subs, o.cls)
		}
		for _, m := range o.cls.mixins {
			m.mixinOf = removeClass(m.mixinOf, o.cls)
		}
	}
	for _, m := range o.mixins {
		m.mixinObjs = removeObj(m.mixinObjs, o)
	}
	if o.class != nil {
		o.class.instances = removeObj(o.class.instances, o)
	}
	delete(in.cmds, o.ns.prefix()+"my")
	delete(in.cmds, o.ns.prefix()+"myclass")
	for _, h := range o.helpers {
		for k, c := range in.cmds {
			if c == h {
				delete(in.cmds, k)
			}
		}
	}
	if !o.ns.dead && o.ns.parent != nil {
		in.deleteNS(o.ns)
	}
	if cur, ok := in.cmds[o.key]; ok && cur == o.cmd {
		delete(in.cmds, o.key)
		if viaMethod {
			in.fireCommandTraces(cur, o.key, "", "delete")
		}
	}
	if first != nil && !viaMethod {
		in.reportBG(first)
		first = nil
	}
	return first
}

func removeClass(l []*ooClass, c *ooClass) []*ooClass {
	for i, x := range l {
		if x == c {
			return append(l[:i:i], l[i+1:]...)
		}
	}
	return l
}

func removeObj(l []*ooObject, o *ooObject) []*ooObject {
	for i, x := range l {
		if x == o {
			return append(l[:i:i], l[i+1:]...)
		}
	}
	return l
}

func listNames(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}

// ooInvoke calls a method of o named by the second word of c.
func (in *Interp) ooInvoke(o *ooObject, c *Call, public bool) (string, error) {
	if o.dead {
		if cur, ok := in.cmds[o.key]; ok && cur == o.cmd && len(c.Args) > 1 {
			return "", ooErr("TCL OO NOMETHOD", "impossible to invoke method %q: no defined method or unknown method", c.Args[1])
		}
		return "", errorf("invalid command name %q", c.Args[0])
	}
	if len(c.Args) < 2 {
		if um := o.methodChain("unknown"); len(um) > 0 && (o.isSlot(in) || um[0].builtin == nil) {
			cc := &ooCall{obj: o, chain: um, name: "unknown", typed: c.Args[0], pub: public, caller: in.curOOCall()}
			return in.ooRun(cc, nil)
		}
		return "", wrongArgs(c.Args[0] + " method ?arg ...?")
	}
	name, args := c.Args[1], c.Args[2:]
	chain, nf, unknown := in.ooBuildChain(o, name, public, true)
	cc := &ooCall{obj: o, chain: chain, name: name, caller: in.curOOCall(), typed: c.Args[0], pub: public, nfilters: nf, unknown: unknown}
	if unknown {
		cc.name = "unknown"
		return in.ooRun(cc, append([]string{name}, args...))
	}
	return in.ooRun(cc, args)
}

// ooBuildChain lists what a call of name on o runs: filters, then the method
// or, failing that, the unknown method.
func (in *Interp) ooBuildChain(o *ooObject, name string, public, running bool) (chain []*ooMethod, nfilters int, unknown bool) {
	chain = o.methodChain(name)
	if len(chain) > 0 && public && !chain[0].public {
		chain = nil
	}
	if running {
		if pm := in.privateMethodFor(o, name); pm != nil {
			chain = append([]*ooMethod{pm}, chain...)
		}
	}
	if len(chain) == 0 {
		chain = o.methodChain("unknown")
		unknown = true
	}
	if fl := o.allFilters(); len(fl) > 0 && !(running && in.inFilter()) {
		var pre []*ooMethod
		seen := map[*ooMethod]bool{}
		for _, f := range fl {
			for _, fm := range o.methodChain(f.name) {
				if seen[fm] {
					continue
				}
				seen[fm] = true
				m := *fm
				m.filterDecl = f.decl
				m.orig = fm
				pre = append(pre, &m)
			}
		}
		if len(pre) > 0 {
			chain = append(pre, chain...)
			nfilters = len(pre)
		}
	}
	return chain, nfilters, unknown
}

// inFilter reports whether a filter is running, as methods it calls are not
// filtered themselves.
func (in *Interp) inFilter() bool {
	for f := in.cur; f != nil; f = f.caller {
		if cc := f.oo; cc != nil {
			if cc.idx < cc.nfilters {
				return true
			}
			if cc.nfilters > 0 {
				return false
			}
		}
	}
	return false
}

// privateMethodFor finds a private method called name that the running
// method may use: one declared by the same class (or object) as the method.
func (in *Interp) privateMethodFor(o *ooObject, name string) *ooMethod {
	cc := in.curOOCall()
	if cc == nil || cc.idx >= len(cc.chain) {
		return nil
	}
	m := cc.chain[cc.idx]
	switch {
	case m.owner != nil:
		pm := m.owner.methods[name]
		if pm == nil || !pm.private {
			return nil
		}
		for _, c := range o.classChainOf() {
			if c == m.owner {
				return pm
			}
		}
		for _, mx := range o.mixins {
			for _, c := range expandClass(mx) {
				if c == m.owner {
					return pm
				}
			}
		}
	case m.ownerO != nil && m.ownerO == o:
		if pm := o.methods[name]; pm != nil && pm.private {
			return pm
		}
	}
	return nil
}

func (in *Interp) curOOCall() *ooCall {
	for f := in.cur; f != nil; f = f.caller {
		if f.oo != nil {
			return f.oo
		}
	}
	return nil
}

// ooRun runs the implementation at cc.idx.
func (in *Interp) ooRun(cc *ooCall, args []string) (string, error) {
	m := cc.chain[cc.idx]
	switch {
	case m.builtin != nil:
		return m.builtin(in, cc, args)
	case m.forward != nil:
		words := append(append([]string(nil), m.forward...), args...)
		saved := in.cur
		savedOO := saved.oo
		saved.oo = cc
		defer func() { saved.oo = savedOO }()
		if _, key, ok := in.findCmdIn(cc.obj.ns, words[0]); ok {
			words[0] = "::" + key
		}
		out, err := in.evalBare(JoinList(words))
		if ex, ok := err.(*Exception); ok && ex.Code == CodeError && ex.ErrorCode == "TCL WRONGARGS" {
			err = in.rewriteForwardArgs(ex, cc, m.forward)
		}
		return out, err
	}
	typed := cc.typed
	if typed == "" {
		typed = cc.obj.name
	}
	words := append([]string{typed, cc.name}, args...)
	if cc.words != nil {
		words = append(append([]string(nil), cc.words...), args...)
	}
	if cc.viaAlias != nil {
		words = append(append([]string(nil), cc.viaAlias...), args...)
	} else if cc.name == "<constructor>" || cc.name == "<destructor>" {
		label := cc.label
		if label == "" {
			label = cc.obj.name
		}
		words = append([]string{label}, args...)
	}
	call := &Call{Args: words}
	in.nextOO = cc
	return in.callProc(m.proc, call)
}

// ooLinkVars gives a method frame the variables its class and object declare.
func (in *Interp) ooLinkVars(f *frame, cc *ooCall) {
	m := cc.chain[cc.idx]
	link := func(name string) {
		if _, taken := f.vars[name]; taken {
			return
		}
		v := cc.obj.ns.vars[name]
		if v == nil {
			v = &variable{}
			cc.obj.ns.vars[name] = v
		}
		f.vars[name] = v
		v.nlinks++
		f.markLink(name)
	}
	if m.owner != nil {
		for _, n := range m.owner.vars {
			link(n)
		}
	} else if m.ownerO != nil {
		for _, n := range m.ownerO.vars {
			link(n)
		}
	}
	mangle := func(id int, n string) {
		if _, taken := f.vars[n]; taken {
			return
		}
		key := strconv.Itoa(id) + " : " + n
		v := cc.obj.ns.vars[key]
		if v == nil {
			v = &variable{}
			cc.obj.ns.vars[key] = v
		}
		f.vars[n] = v
		v.nlinks++
		f.markLink(n)
	}
	if m.owner != nil {
		for _, n := range m.owner.privVars {
			mangle(m.owner.obj.id, n)
		}
	} else if m.ownerO != nil {
		for _, n := range m.ownerO.privVars {
			mangle(m.ownerO.id, n)
		}
	}
}

func (in *Interp) ooFindObject(name string) (*ooObject, error) {
	cmd, _, ok := in.findCmd(name)
	if ok {
		cmd = in.followImport(cmd)
	}
	if !ok || cmd == nil || cmd.ooObj == nil {
		return nil, ooErr("TCL LOOKUP OBJECT "+name, "%s does not refer to an object", name)
	}
	return cmd.ooObj, nil
}

func (in *Interp) ooFindClass(name string) (*ooClass, error) {
	o, err := in.ooFindObject(name)
	if err != nil {
		return nil, err
	}
	if o.cls == nil {
		return nil, ooErr("TCL LOOKUP CLASS "+name, "%s does not refer to a class", name)
	}
	return o.cls, nil
}

// ooMakeClass turns the object into a class with the given superclasses.
func (in *Interp) ooMakeClass(o *ooObject, supers []*ooClass) *ooClass {
	cl := &ooClass{obj: o, methods: map[string]*ooMethod{}, supers: supers}
	o.cls = cl
	for _, s := range supers {
		s.subs = append(s.subs, cl)
	}
	return cl
}

func (in *Interp) registerOO() {
	st := &ooState{byKey: map[string]*ooObject{}}
	in.oo = st
	st.helpers = in.globalNS.walk([]string{"oo", "Helpers"}, true)
	st.defNS = in.globalNS.walk([]string{"oo", "define"}, true)
	st.objNS = in.globalNS.walk([]string{"oo", "objdefine"}, true)
	mk := func(name string) *ooObject {
		key := "oo::" + name
		o := &ooObject{name: "::" + key, key: key, methods: map[string]*ooMethod{}}
		st.next++
		o.ns = in.newOONamespace("::oo::Obj" + strconv.Itoa(st.next))
		cmd := &command{name: key, ooObj: o, ooKind: "object"}
		cmd.fn = func(in *Interp, c *Call) (string, error) { return in.ooInvoke(o, c, true) }
		cmd.onDelete = func() { in.ooDestroy(o, false) }
		o.cmd = cmd
		in.cmds[key] = cmd
		return o
	}
	objO, clsO := mk("object"), mk("class")
	st.object = in.ooMakeClass(objO, nil)
	st.class = in.ooMakeClass(clsO, []*ooClass{st.object})
	objO.class, clsO.class = st.class, st.class
	st.class.instances = []*ooObject{objO, clsO}
	st.next = 20
	in.registerOOBuiltins()
	in.globalNS.walk([]string{"oo"}, true).vars["version"] = &variable{val: "1.1.0", defined: true}
	in.globalNS.walk([]string{"oo"}, true).vars["patchlevel"] = &variable{val: "1.1.0", defined: true}
	in.registerOODefine()
	in.registerOOHelpers()
	in.Register("oo::define", cmdOODefine)
	in.Register("oo::objdefine", cmdOOObjdefine)
	in.Register("oo::copy", cmdOOCopy)
	st.class.defClass = st.defNS
	st.object.defInst = st.objNS
	st.class.ctor = &ooMethod{name: "<constructor>", owner: st.class, kind: "constructor", public: true, builtin: func(in *Interp, cc *ooCall, args []string) (string, error) {
		if len(args) > 1 {
			return "", wrongArgs(cc.label + " ?definitionScript?")
		}
		if len(args) == 1 {
			if err := in.ooDefine(&ooDef{obj: cc.obj, cls: cc.obj.cls}, args[0]); err != nil {
				return "", err
			}
		}
		return "", nil
	}}
	in.registerOOSlots()
	in.trimOOTo86()
	in.Register("oo::DelegateName", func(in *Interp, c *Call) (string, error) {
		return c.Args[1] + ":: oo ::delegate", nil
	})
}

func (in *Interp) addBuiltin(c *ooClass, name string, public bool, fn func(in *Interp, cc *ooCall, args []string) (string, error)) {
	c.methods[name] = &ooMethod{name: name, builtin: fn, public: public, owner: c, kind: "method"}
}

func (in *Interp) registerOOBuiltins() {
	st := in.oo
	in.addBuiltin(st.object, "destroy", true, func(in *Interp, cc *ooCall, args []string) (string, error) {
		if len(args) != 0 {
			return "", wrongArgs(cc.disp() + " destroy")
		}
		return "", in.ooDestroy(cc.obj, true)
	})
	in.addBuiltin(st.object, "eval", false, func(in *Interp, cc *ooCall, args []string) (string, error) {
		if len(args) == 0 {
			return "", wrongArgs(cc.disp() + " eval arg ?arg ...?")
		}
		f := &frame{vars: cc.obj.ns.vars, level: in.cur.level + 1, caller: in.cur, ns: cc.obj.ns, nsFrame: true, oo: cc}
		saved := in.cur
		in.cur = f
		defer func() { in.cur = saved }()
		r, err := in.Eval(concatArgs(args))
		if e, ok := err.(*Exception); ok && e.Code == CodeError {
			who := cc.obj.name
			if !cc.pub {
				who = cc.disp()
			}
			addContext(err, "in \"%s eval\" script line %d", who, e.Line)
		}
		return r, err
	})
	in.addBuiltin(st.object, "variable", false, func(in *Interp, cc *ooCall, args []string) (string, error) {
		fr := in.cur
		for _, n := range args {
			if strings.Contains(n, "::") {
				return "", errorf("variable name %q illegal: must not contain namespace separator", n)
			}
			if strings.HasSuffix(n, ")") && strings.Contains(n, "(") {
				return "", errorf("can't define %q: name refers to an element in an array", n)
			}
			key := privVarKey(in.curOOCall(), n)
			v := cc.obj.ns.vars[key]
			if v == nil {
				v = &variable{}
				cc.obj.ns.vars[key] = v
			}
			fr.vars[n] = v
			v.nlinks++
			fr.markLink(n)
		}
		return "", nil
	})
	in.addBuiltin(st.object, "varname", false, func(in *Interp, cc *ooCall, args []string) (string, error) {
		if len(args) != 1 {
			return "", wrongArgs(cc.disp() + " varname varName")
		}
		key := privVarKey(in.curOOCall(), args[0])
		if v := cc.obj.ns.vars[key]; v != nil && v.linkArr != nil {
			// A variable linked to an array element names that element.
			if q := in.qualifiedVarName(v.linkArr, in.globalNS); q != "" {
				return q + "(" + v.linkKey + ")", nil
			}
		}
		if cc.obj.ns.vars[key] == nil && !strings.Contains(args[0], "(") {
			cc.obj.ns.vars[key] = &variable{}
		}
		return cc.obj.ns.name + "::" + key, nil
	})
	in.addBuiltin(st.object, "unknown", false, func(in *Interp, cc *ooCall, args []string) (string, error) {
		if len(args) == 0 {
			return "", wrongArgs(cc.disp() + " unknown ?arg ...?")
		}
		o := cc.obj
		name := args[0]
		scopes := map[int]bool{scopePublic: true}
		if !cc.pub {
			scopes[scopeUnexported] = true
		}
		names := o.listMethods(true, scopes)
		if cc.caller != nil && cc.caller.idx < len(cc.caller.chain) {
			// The caller's own private methods are visible to it.
			cm := cc.caller.chain[cc.caller.idx]
			var pm map[string]*ooMethod
			switch {
			case cm.owner != nil:
				pm = cm.owner.methods
			case cm.ownerO != nil && cm.ownerO == o:
				pm = cm.ownerO.methods
			}
			for n, m := range pm {
				if m.private && !m.placeholder {
					names = append(names, n)
				}
			}
			sort.Strings(names)
		}
		if len(names) == 0 {
			return "", ooErr("TCL LOOKUP METHOD "+name, "object %q has no visible methods", o.name)
		}
		return "", ooErr("TCL LOOKUP METHOD "+name, "unknown method %q: must be %s", name, listNames(names))
	})
	in.addBuiltin(st.object, "<cloned>", false, func(in *Interp, cc *ooCall, args []string) (string, error) {
		if len(args) != 1 {
			return "", wrongArgs(cc.disp() + " <cloned> originObject")
		}
		return "", nil
	})
	create := func(in *Interp, cc *ooCall, args []string, withNS bool) (string, error) {
		cls := cc.obj.cls
		if len(args) < 1 || (withNS && len(args) < 2) {
			u := cc.disp() + " create objectName ?arg ...?"
			if withNS {
				u = cc.disp() + " createWithNamespace objectName namespaceName ?arg ...?"
			}
			return "", wrongArgs(u)
		}
		name := args[0]
		nsName, rest := "", args[1:]
		if withNS {
			nsName, rest = args[1], args[2:]
		}
		return in.ooInstantiate(cls, name, nsName, rest, cc.disp()+" create "+name)
	}
	in.addBuiltin(st.class, "create", true, func(in *Interp, cc *ooCall, args []string) (string, error) {
		return create(in, cc, args, false)
	})
	in.addBuiltin(st.class, "createWithNamespace", false, func(in *Interp, cc *ooCall, args []string) (string, error) {
		return create(in, cc, args, true)
	})
	in.addBuiltin(st.class, "new", true, func(in *Interp, cc *ooCall, args []string) (string, error) {
		in.oo.next++
		name := "::oo::Obj" + strconv.Itoa(in.oo.next)
		in.oo.next--
		return in.ooInstantiate(cc.obj.cls, name, "", args, cc.disp()+" new")
	})
}

// ooInstantiate creates an object of cls and runs its constructors.
func (in *Interp) ooInstantiate(cls *ooClass, name, nsName string, args []string, label string) (string, error) {
	isMeta := false
	for _, c := range expandClass(cls) {
		if c == in.oo.class {
			isMeta = true
		}
	}
	if isMeta && cls.obj != nil {
		return in.ooCreateClass(cls, name, nsName, args)
	}
	o, err := in.ooCreateObject(cls, name, nsName)
	if err != nil {
		return "", err
	}
	if err := in.ooConstruct(o, args, label); err != nil {
		_ = in.ooDestroy(o, false)
		return "", err
	}
	return o.name, nil
}

func (in *Interp) ooConstruct(o *ooObject, args []string, label string) error {
	var chain []*ooMethod
	for _, m := range o.mixins {
		for _, c := range expandClass(m) {
			if c.ctor != nil {
				chain = append(chain, c.ctor)
			}
		}
	}
	for _, c := range o.classChainOf() {
		if c.ctor != nil {
			chain = append(chain, c.ctor)
		}
	}
	if len(chain) == 0 {
		return nil
	}
	cc := &ooCall{obj: o, chain: chain, name: "<constructor>", label: label}
	_, err := in.ooRun(cc, args)
	if err == nil && (o.dead || o.dying) {
		return ooErr("TCL OO STILL_CREATING", "object deleted in constructor")
	}
	return err
}

// ooCreateClass makes a new class (an instance of the metaclass cls).
func (in *Interp) ooCreateClass(meta *ooClass, name, nsName string, args []string) (string, error) {
	o, err := in.ooCreateObject(meta, name, nsName)
	if err != nil {
		return "", err
	}
	in.ooMakeClass(o, []*ooClass{in.oo.object})
	// A metaclass constructor runs with the definition script as argument;
	// the default one just evaluates it.
	var chain []*ooMethod
	for _, c := range expandClass(meta) {
		if c.ctor != nil {
			chain = append(chain, c.ctor)
		}
	}
	if len(chain) == 0 {
		chain = []*ooMethod{in.oo.class.ctor}
	}
	cc := &ooCall{obj: o, chain: chain, name: "<constructor>", label: meta.obj.name + " create " + name}
	if _, err := in.ooRun(cc, args); err != nil {
		_ = in.ooDestroy(o, false)
		return "", err
	}
	return o.name, nil
}

func (o *ooObject) isSlot(in *Interp) bool {
	for _, c := range o.classChainOf() {
		if c == in.oo.slot {
			return true
		}
	}
	return false
}

// privVarKey is the namespace variable behind name for the running method:
// a private variable of its class or object has a mangled name.
func privVarKey(cc *ooCall, name string) string {
	if cc == nil || cc.idx >= len(cc.chain) {
		return name
	}
	m := cc.chain[cc.idx]
	if m.owner != nil {
		for _, n := range m.owner.privVars {
			if n == name {
				return strconv.Itoa(m.owner.obj.id) + " : " + name
			}
		}
	} else if m.ownerO != nil {
		for _, n := range m.ownerO.privVars {
			if n == name {
				return strconv.Itoa(m.ownerO.id) + " : " + name
			}
		}
	}
	return name
}

// callElements describes a call chain the way "info object call" and
// "self call" do: type, name, declarer and implementation of each step.
func (in *Interp) callElements(chain []*ooMethod, nfilters int, name string, unknown bool) string {
	var out []string
	for i, x := range chain {
		typ, nm := "method", name
		switch {
		case i < nfilters:
			typ, nm = "filter", x.name
		case unknown:
			typ, nm = "unknown", "unknown"
		case x.private:
			typ = "private"
		}
		decl := "object"
		if x.owner != nil {
			decl = x.owner.obj.name
		}
		impl := "method"
		switch {
		case x.builtin != nil:
			impl = "core method: " + QuoteElement(x.name, false)
			impl = `core method: "` + x.name + `"`
		case x.forward != nil:
			impl = "forward"
		}
		out = append(out, JoinList([]string{typ, nm, decl, impl}))
	}
	return JoinList(out)
}

// rewriteForwardArgs makes a wrong-args error from a forwarded command read
// as if the forwarding method had been called.
func (in *Interp) rewriteForwardArgs(ex *Exception, cc *ooCall, fwd []string) error {
	const pre = `wrong # args: should be "`
	if !strings.HasPrefix(ex.Value, pre) || !strings.HasSuffix(ex.Value, `"`) {
		return ex
	}
	e := strings.Fields(strings.TrimSuffix(strings.TrimPrefix(ex.Value, pre), `"`))
	k := 1
	if len(fwd) >= 2 && len(e) >= 2 && e[1] == fwd[1] {
		k = 2
	}
	if len(e) < k {
		return ex
	}
	skip := len(fwd) - k
	if skip < 0 || k+skip > len(e) {
		skip = 0
	}
	typed := cc.typed
	if typed == "" {
		typed = cc.obj.name
	}
	out := append([]string{typed, cc.name}, e[k+skip:]...)
	n := *ex
	n.Value = pre + strings.Join(out, " ") + `"`
	return &n
}

// qualifiedVarName finds the fully qualified name of the variable v among
// the variables of ns and its descendants.
func (in *Interp) qualifiedVarName(v *variable, ns *namespace) string {
	for n, x := range ns.vars {
		if x == v {
			if ns.parent == nil {
				return "::" + n
			}
			return ns.name + "::" + n
		}
	}
	for _, ch := range ns.children {
		if q := in.qualifiedVarName(v, ch); q != "" {
			return q
		}
	}
	return ""
}

// trimOOTo86 removes the TclOO commands that Tcl 9 added to 8.6's set.
func (in *Interp) trimOOTo86() {
	for _, name := range []string{
		"::oo::define::classmethod", "::oo::define::definitionnamespace", "::oo::define::initialise",
		"::oo::define::initialize", "::oo::define::private", "::oo::objdefine::private", "::oo::objdefine::self",
		"::oo::Helpers::callback", "::oo::Helpers::classvariable", "::oo::Helpers::link", "::oo::Helpers::mymethod",
	} {
		delete(in.cmds, name)
	}
}
