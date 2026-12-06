package tcl

import (
	"sort"
	"strconv"
	"strings"

	"github.com/jfetkotto/upfparse/internal/tcl/parse"
)

func ooVisibleByName(name string) bool {
	return name == "" || !(name[0] >= 'A' && name[0] <= 'Z')
}

// ooDefine evaluates a definition script with the define commands available.
func (in *Interp) ooDefine(d *ooDef, script string) error {
	_, err := in.ooDefineScript(d, script)
	return err
}

// ooDefineScript runs a definition script, adding its context to an error.
func (in *Interp) ooDefineScript(d *ooDef, script string) (string, error) {
	return in.ooDefineScriptWith(d, func() (string, error) { return in.Eval(script) })
}

// ooDefineScriptWith is ooDefineScript for a script that run evaluates.
func (in *Interp) ooDefineScriptWith(d *ooDef, run func() (string, error)) (string, error) {
	r, err := in.ooDefineRun(d, run)
	if e, ok := err.(*Exception); ok && e.Code == CodeError {
		name := d.obj.name
		if len(name) > 30 {
			name = name[:30] + "..."
		}
		what := "object"
		switch {
		case d.cls != nil:
			what = "class"
		case d.obj.cls != nil && d.selfDef:
			what = "class object"
		}
		addContext(err, "in definition script for %s \"%s\" line %d", what, name, e.Line)
	}
	return r, err
}

// ooDefineDirect runs one definition command given as words.
func (in *Interp) ooDefineDirect(d *ooDef, c *Call) (string, error) {
	words := c.Args[2:]
	call := &Call{Args: words, Cmd: c.Cmd, Pos: c.Pos, expanded: true}
	if !c.expanded && c.Cmd != nil && len(c.Cmd.Words) > 2 {
		call.words = c.Cmd.Words[2:]
	}
	return in.ooDefineRun(d, func() (string, error) { return in.invoke(call) })
}

func (in *Interp) ooDefineRun(d *ooDef, run func() (string, error)) (string, error) {
	st := in.oo
	st.def = append(st.def, d)
	defer func() { st.def = st.def[:len(st.def)-1] }()
	ns := st.defNS
	if d.object {
		ns = st.objNS
	}
	if d.ns == nil {
		d.ns = in.cur.ns
	}
	f := &frame{vars: ns.vars, level: in.cur.level + 1, caller: in.cur, ns: ns, nsFrame: true, def: d}
	saved := in.cur
	in.cur = f
	defer func() { in.cur = saved }()
	return run()
}

func (in *Interp) ooCurDef() (*ooDef, error) {
	f := in.cur
	if f.def == nil && f.oo != nil && f.oo.obj.isSlot(in) {
		// A slot's methods act for the definition script that called them.
		for g := f.caller; g != nil; g = g.caller {
			if g.def != nil {
				return g.def, nil
			}
			if g.oo == nil || !g.oo.obj.isSlot(in) {
				break
			}
		}
	}
	if f.def != nil {
		return f.def, nil
	}
	return nil, ooErr("TCL OO MONKEY_BUSINESS", "this command may only be called from within the context of an ::oo::define or ::oo::objdefine command")
}

func (in *Interp) ooDefineEntry(obj bool, c *Call) (string, error) {
	cmd := "oo::define"
	if obj {
		cmd = "oo::objdefine"
	}
	if len(c.Args) < 3 {
		return "", wrongArgs(cmd + " " + map[bool]string{false: "class", true: "object"}[obj] + " arg ?arg ...?")
	}
	o, err := in.ooFindObject(c.Args[1])
	if err != nil {
		return "", err
	}
	d := &ooDef{obj: o, object: obj, ns: in.cur.ns}
	if len(c.Args) > 3 {
		d.prefix = cmd + " " + c.Args[1] + " "
	}
	if !obj {
		if o.cls == nil {
			return "", ooErr("TCL LOOKUP CLASS "+c.Args[1], "%s does not refer to a class", c.Args[1])
		}
		d.cls = o.cls
	}
	if len(c.Args) == 3 {
		return in.ooDefineScriptWith(d, func() (string, error) { return in.evalBody(c, 2) })
	}
	return in.ooDefineDirect(d, c)
}

func cmdOODefine(in *Interp, c *Call) (string, error)    { return in.ooDefineEntry(false, c) }
func cmdOOObjdefine(in *Interp, c *Call) (string, error) { return in.ooDefineEntry(true, c) }

func (in *Interp) newMethodProc(name, params, body string, c *Call, bodyIdx, skip int) (*procDef, error) {
	plist, err := SplitList(params)
	if err != nil {
		return nil, err
	}
	ps, err := parseParams(plist)
	if err != nil {
		return nil, err
	}
	p := &procDef{name: name, ns: in.cur.ns, body: body, params: ps, file: in.file, method: true, skip: skip}
	if w := c.Word(bodyIdx); w != nil && w.InnerPos.Line >= 0 {
		p.bodyPos, p.conts = w.InnerPos, w.Conts
		if f, ok := in.topSource(); ok && w.Kind == parse.Braced {
			p.abs, p.file = true, f
		}
	}
	return p, nil
}

func (in *Interp) registerOODefine() {
	st := in.oo
	reg := func(ns *namespace, name string, obj bool, fn func(in *Interp, d *ooDef, c *Call) (string, error)) {
		key := ns.prefix() + name
		in.cmds[key] = &command{name: key, fn: func(in *Interp, c *Call) (string, error) {
			d, err := in.ooCurDef()
			if err != nil {
				return "", err
			}
			if d.obj.dead {
				return "", ooErr("TCL OO MONKEY_BUSINESS", "this command cannot be called when the object has been deleted")
			}
			if d.object != obj || (!d.object && d.obj.cls != d.cls) {
				return "", ooErr("TCL OO MONKEY_BUSINESS", "attempt to misuse API")
			}
			return fn(in, d, c)
		}}
	}
	private := false
	_ = private
	for _, isObj := range []bool{false, true} {
		ns := st.defNS
		if isObj {
			ns = st.objNS
		}
		obj := isObj
		reg(ns, "method", obj, func(in *Interp, d *ooDef, c *Call) (string, error) {
			return in.ooDefMethod(d, c, false)
		})
		reg(ns, "private", obj, func(in *Interp, d *ooDef, c *Call) (string, error) {
			if len(c.Args) < 2 {
				return "", d.wrong("private cmdName ?arg ...?")
			}
			sub := *d
			sub.priv = true
			if len(c.Args) == 2 {
				return in.ooDefineScript(&sub, c.Args[1])
			}
			call := &Call{Args: c.Args[1:], Cmd: c.Cmd, Pos: c.Pos, expanded: true}
			if !c.expanded && c.Cmd != nil && len(c.Cmd.Words) > 1 {
				call.words = c.Cmd.Words[1:]
			}
			return in.ooDefineRun(&sub, func() (string, error) { return in.invoke(call) })
		})
		reg(ns, "forward", obj, func(in *Interp, d *ooDef, c *Call) (string, error) {
			if len(c.Args) < 3 {
				return "", d.wrong("forward name cmdName ?arg ...?")
			}
			in.ooAddMethod(d, &ooMethod{name: c.Args[1], forward: append([]string(nil), c.Args[2:]...), public: ooVisibleByName(c.Args[1]) && !d.priv, private: d.priv, kind: "forward"})
			return "", nil
		})
		reg(ns, "export", obj, func(in *Interp, d *ooDef, c *Call) (string, error) {
			return in.ooExport(d, c.Args[1:], true)
		})
		reg(ns, "unexport", obj, func(in *Interp, d *ooDef, c *Call) (string, error) {
			return in.ooExport(d, c.Args[1:], false)
		})
		reg(ns, "renamemethod", obj, func(in *Interp, d *ooDef, c *Call) (string, error) {
			if len(c.Args) != 3 {
				return "", d.wrong("renamemethod fromName toName")
			}
			ms := in.ooMethods(d)
			m := ms[c.Args[1]]
			if m == nil {
				return "", ooErr("TCL LOOKUP METHOD "+c.Args[1], "method %q does not exist", c.Args[1])
			}
			if ms[c.Args[2]] != nil {
				return "", ooErr("TCL OO RENAME_TO_EXISTING", "method called %q already exists", c.Args[2])
			}
			delete(ms, c.Args[1])
			nm := *m
			nm.name = c.Args[2]
			ms[c.Args[2]] = &nm
			return "", nil
		})
		reg(ns, "deletemethod", obj, func(in *Interp, d *ooDef, c *Call) (string, error) {
			ms := in.ooMethods(d)
			for _, n := range c.Args[1:] {
				if ms[n] == nil {
					return "", ooErr("TCL LOOKUP METHOD "+n, "method %q does not exist", n)
				}
			}
			for _, n := range c.Args[1:] {
				delete(ms, n)
			}
			return "", nil
		})
	}
	// Class definition only.
	reg(st.defNS, "constructor", false, func(in *Interp, d *ooDef, c *Call) (string, error) {
		if len(c.Args) != 3 {
			return "", d.wrong("constructor arguments body")
		}
		p, err := in.newMethodProc("<constructor>", c.Args[1], c.Args[2], c, 2, 0)
		if err != nil {
			return "", err
		}
		d.cls.ctor = &ooMethod{name: "<constructor>", proc: p, owner: d.cls, kind: "constructor"}
		return "", nil
	})
	reg(st.defNS, "destructor", false, func(in *Interp, d *ooDef, c *Call) (string, error) {
		if len(c.Args) != 2 {
			return "", d.wrong("destructor body")
		}
		p, err := in.newMethodProc("<destructor>", "", c.Args[1], c, 1, 0)
		if err != nil {
			return "", err
		}
		d.cls.dtor = &ooMethod{name: "<destructor>", proc: p, owner: d.cls, kind: "destructor"}
		return "", nil
	})
	reg(st.defNS, "initialise", false, func(in *Interp, d *ooDef, c *Call) (string, error) {
		if len(c.Args) != 2 {
			return "", d.wrong("initialise script")
		}
		f := &frame{vars: d.obj.ns.vars, level: in.cur.level + 1, caller: in.cur, ns: d.obj.ns, nsFrame: true}
		saved := in.cur
		in.cur = f
		defer func() { in.cur = saved }()
		return in.Eval(c.Args[1])
	})
	in.cmds[st.defNS.prefix()+"initialize"] = in.cmds[st.defNS.prefix()+"initialise"]
	reg(st.defNS, "definitionnamespace", false, func(in *Interp, d *ooDef, c *Call) (string, error) {
		a := c.Args[1:]
		if len(a) < 1 || len(a) > 2 {
			return "", wrongArgs("definitionnamespace ?kind? namespace")
		}
		inst := false
		if len(a) == 2 {
			switch a[0] {
			case "-class":
			case "-instance":
				inst = true
			default:
				return "", ooErr("TCL LOOKUP INDEX kind", "bad kind %q: must be -class or -instance", a[0])
			}
			a = a[1:]
		}
		saved := in.cur.ns
		if d.ns != nil {
			in.cur.ns = d.ns
		}
		ns := in.findNS(a[0], false)
		in.cur.ns = saved
		if ns == nil {
			return "", ooErr("TCL LOOKUP NAMESPACE "+a[0], "namespace %q not found", a[0])
		}
		if inst {
			d.cls.defInst = ns
		} else {
			d.cls.defClass = ns
		}
		return "", nil
	})
	reg(st.defNS, "classmethod", false, func(in *Interp, d *ooDef, c *Call) (string, error) {
		if len(c.Args) < 3 || len(c.Args) > 4 {
			return "", d.wrong("classmethod name ?args body?")
		}
		return in.ooDefMethod(&ooDef{obj: d.obj, object: true}, c, false)
	})
	reg(st.defNS, "self", false, func(in *Interp, d *ooDef, c *Call) (string, error) {
		if len(c.Args) < 2 {
			return d.obj.name, nil
		}
		sub := &ooDef{obj: d.obj, object: true, prefix: d.prefix, selfDef: true, priv: d.priv, ns: d.ns}
		if len(c.Args) == 2 {
			return in.ooDefineScript(sub, c.Args[1])
		}
		call := &Call{Args: c.Args[1:], Cmd: c.Cmd, Pos: c.Pos, expanded: true}
		return in.ooDefineRun(sub, func() (string, error) { return in.invoke(call) })
	})
	reg(st.objNS, "self", true, func(in *Interp, d *ooDef, c *Call) (string, error) {
		if len(c.Args) != 1 {
			return "", wrongArgs("self")
		}
		return d.obj.name, nil
	})
	reg(st.objNS, "class", true, func(in *Interp, d *ooDef, c *Call) (string, error) {
		if len(c.Args) != 2 {
			return "", d.wrong("class className")
		}
		cl, err := in.ooFindClass(c.Args[1])
		if err != nil {
			return "", err
		}
		o := d.obj
		switch {
		case o == st.object.obj:
			return "", ooErr("TCL OO MONKEY_BUSINESS", "may not modify the class of the root object class")
		case o == st.class.obj:
			return "", ooErr("TCL OO MONKEY_BUSINESS", "may not modify the class of the class of classes")
		case o.cls != nil && o.cls == cl:
			return "", ooErr("TCL OO MONKEY_BUSINESS", "may not change classes into an instance of themselves")
		}
		isMeta := false
		for _, x := range expandClass(cl) {
			if x == st.class {
				isMeta = true
			}
		}
		if o.cls == nil && isMeta {
			// An object becomes a class.
			in.ooMakeClass(o, []*ooClass{st.object})
		} else if o.cls != nil && !isMeta {
			// A class becomes a plain object: what depends on it goes.
			for _, sub := range append([]*ooClass(nil), o.cls.subs...) {
				_ = in.ooDestroy(sub.obj, false)
			}
			for _, inst := range append([]*ooObject(nil), o.cls.instances...) {
				if inst != o {
					_ = in.ooDestroy(inst, false)
				}
			}
			for _, s := range o.cls.supers {
				s.subs = removeClass(s.subs, o.cls)
			}
			// Nothing mixes in what is no longer a class.
			for _, m := range o.cls.mixinObjs {
				m.mixins = removeClass(m.mixins, o.cls)
			}
			for _, m := range o.cls.mixinOf {
				m.mixins = removeClass(m.mixins, o.cls)
			}
			o.cls.mixinObjs, o.cls.mixinOf = nil, nil
			o.cls = nil
		}
		if o.class != nil {
			o.class.instances = removeObj(o.class.instances, o)
		}
		o.class = cl
		cl.instances = append(cl.instances, o)
		return "", nil
	})
}

func (in *Interp) ooMethods(d *ooDef) map[string]*ooMethod {
	if d.cls != nil {
		return d.cls.methods
	}
	return d.obj.methods
}

func (in *Interp) ooAddMethod(d *ooDef, m *ooMethod) {
	m.owner = d.cls
	if d.cls == nil {
		m.ownerO = d.obj
	}
	in.ooMethods(d)[m.name] = m
}

func (in *Interp) ooDefMethod(d *ooDef, c *Call, private bool) (string, error) {
	// c.Args is: method name ?flag? args body.
	a := c.Args[1:]
	if len(a) != 3 && len(a) != 4 {
		return "", d.wrong("method name ?option? args body")
	}
	private = private || d.priv
	pub, priv := ooVisibleByName(a[0]), private
	argIdx := 1
	if len(a) == 4 {
		switch a[1] {
		case "-export":
			pub, priv = true, false
		case "-unexport":
			pub, priv = false, false
		case "-private":
			pub, priv = false, true
		default:
			return "", ooErr("TCL LOOKUP INDEX flag", "bad export flag %q: must be -export, -private, or -unexport", a[1])
		}
		argIdx = 2
	} else if priv {
		pub = false
	}
	p, err := in.newMethodProc(a[0], a[argIdx], a[argIdx+1], c, argIdx+2, 1)
	if err != nil {
		return "", err
	}
	in.ooAddMethod(d, &ooMethod{name: a[0], proc: p, public: pub && !priv, private: priv, kind: "method"})
	return "", nil
}

func (in *Interp) ooDefVariable(d *ooDef, names []string, private bool) (string, error) {
	for _, n := range names {
		if strings.Contains(n, "::") {
			return "", errorf("invalid declared variable name %q: must not contain namespace separators", n)
		}
		if strings.HasSuffix(n, ")") && strings.Contains(n, "(") {
			return "", errorf("invalid declared variable name %q: must not refer to an array element", n)
		}
	}
	private = private || d.priv
	var uniq []string
	seen := map[string]bool{}
	for _, n := range names {
		if !seen[n] {
			seen[n] = true
			uniq = append(uniq, n)
		}
	}
	names = uniq
	switch {
	case d.cls != nil && private:
		d.cls.privVars = names
	case d.cls != nil:
		d.cls.vars = names
	case private:
		d.obj.privVars = names
	default:
		d.obj.vars = names
	}
	return "", nil
}

func (in *Interp) ooExport(d *ooDef, names []string, on bool) (string, error) {
	ms := in.ooMethods(d)
	for _, n := range names {
		m := ms[n]
		if m == nil {
			// Inherit a copy so the visibility applies to this level.
			var base *ooMethod
			if d.cls != nil {
				for _, c := range expandClass(d.cls) {
					if mm := c.methods[n]; mm != nil {
						base = mm
						break
					}
				}
			} else if ch := d.obj.methodChain(n); len(ch) > 0 {
				base = ch[0]
			}
			if base == nil {
				ms[n] = &ooMethod{name: n, placeholder: true, public: on, owner: d.cls, ownerO: d.obj}
				if d.cls != nil {
					ms[n].ownerO = nil
				}
				continue
			}
			cp := *base
			m = &cp
			ms[n] = m
		}
		m.public = on
		m.private = false
	}
	return "", nil
}

func cmdOOCopy(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 || len(c.Args) > 4 {
		return "", wrongArgs("oo::copy sourceName ?targetName? ?targetNamespace?")
	}
	src, err := in.ooFindObject(c.Args[1])
	if err != nil {
		return "", err
	}
	if len(c.Args) > 3 && in.globalNS.walk(nsSegments(c.Args[3]), false) != nil {
		return "", ooErr("TCL OO NAMESPACE_IN_USE", "%s refers to an existing namespace", c.Args[3])
	}
	name := ""
	if len(c.Args) > 2 && c.Args[2] != "" {
		name = c.Args[2]
	} else {
		in.oo.next++
		name = "::oo::Obj" + strconv.Itoa(in.oo.next)
		in.oo.next--
	}
	nsName := ""
	if len(c.Args) > 3 {
		nsName = c.Args[3]
	}
	var o *ooObject
	if src.cls != nil {
		_, err := in.ooCreateClass(src.class, name, nsName, nil)
		if err != nil {
			return "", err
		}
		o, _ = in.ooFindObject(name)
		cl := o.cls
		sc := src.cls
		for _, s := range cl.supers {
			s.subs = removeClass(s.subs, cl)
		}
		cl.supers = append([]*ooClass(nil), sc.supers...)
		for _, s := range cl.supers {
			s.subs = append(s.subs, cl)
		}
		for n, m := range sc.methods {
			cp := *m
			cp.owner = cl
			cl.methods[n] = &cp
		}
		if sc.ctor != nil {
			cp := *sc.ctor
			cp.owner = cl
			cl.ctor = &cp
		}
		if sc.dtor != nil {
			cp := *sc.dtor
			cp.owner = cl
			cl.dtor = &cp
		}
		cl.vars = append([]string(nil), sc.vars...)
		cl.mixins = append([]*ooClass(nil), sc.mixins...)
		cl.filters = append([]string(nil), sc.filters...)
	} else {
		o, err = in.ooCreateObject(src.class, name, nsName)
		if err != nil {
			return "", err
		}
	}
	for n, m := range src.methods {
		cp := *m
		cp.ownerO = o
		o.methods[n] = &cp
	}
	o.vars = append([]string(nil), src.vars...)
	o.mixins = append([]*ooClass(nil), src.mixins...)
	o.filters = append([]string(nil), src.filters...)
	for n, v := range src.ns.vars {
		nv := &variable{val: v.val, defined: v.defined, isArray: v.isArray}
		if v.isArray {
			nv.arr = map[string]string{}
			for k, x := range v.arr {
				nv.arr[k] = x
			}
		}
		o.ns.vars[n] = nv
	}
	// Procedures in the source's namespace are copied too.
	sp, dp := src.ns.prefix(), o.ns.prefix()
	for k, cmd := range in.cmds {
		if cmd.proc == nil || !strings.HasPrefix(k, sp) || strings.Contains(k[len(sp):], "::") {
			continue
		}
		cp := *cmd
		pp := *cmd.proc
		pp.ns = o.ns
		cp.proc = &pp
		cp.name = dp + k[len(sp):]
		in.cmds[cp.name] = &cp
	}
	if chain := o.methodChain("<cloned>"); len(chain) > 0 {
		cc := &ooCall{obj: o, chain: chain, name: "<cloned>", typed: o.name, caller: in.curOOCall()}
		if _, err := in.ooRun(cc, []string{src.name}); err != nil {
			return "", err
		}
	}
	return o.name, nil
}

// Helpers available inside methods: self, next, nextto, classvariable,
// mymethod, callback and link.
func (in *Interp) registerOOHelpers() {
	h := in.oo.helpers
	reg := func(name string, fn CmdFunc) {
		key := h.prefix() + name
		in.cmds[key] = &command{name: key, fn: fn}
	}
	need := func(in *Interp, what string) (*ooCall, error) {
		cc := in.curOOCall()
		if cc == nil {
			return nil, ooErr("TCL OO CONTEXT_REQUIRED", "%s may only be called from inside a method call", what)
		}
		return cc, nil
	}
	reg("self", func(in *Interp, c *Call) (string, error) {
		cc, err := need(in, "self")
		if err != nil {
			return "", err
		}
		if len(c.Args) == 1 {
			return cc.obj.name, nil
		}
		subs := []string{"call", "caller", "class", "filter", "method", "namespace", "next", "object", "target"}
		sub, err := matchWord(c.Args[1], subs, "subcommand", true)
		if err != nil {
			return "", err
		}
		m := cc.chain[cc.idx]
		switch sub {
		case "object":
			return cc.obj.name, nil
		case "namespace":
			return cc.obj.ns.name, nil
		case "class":
			if m.owner != nil {
				return m.owner.obj.name, nil
			}
			return "", ooErr("TCL OO MISSING_CLASS", "method not defined by a class")
		case "method":
			if cc.idx < cc.nfilters {
				return m.name, nil
			}
			return cc.name, nil
		case "filter":
			if cc.idx >= cc.nfilters {
				return "", ooErr("TCL OO UNMATCHED_CONTEXT", "not inside a filtering context")
			}
			if m.filterDecl != nil {
				return JoinList([]string{m.filterDecl.obj.name, "class", m.name}), nil
			}
			return JoinList([]string{cc.obj.name, "object", m.name}), nil
		case "target":
			if cc.idx >= cc.nfilters {
				return "", ooErr("TCL OO UNMATCHED_CONTEXT", "not inside a filtering context")
			}
			t := cc.chain[cc.nfilters]
			decl := cc.obj.name
			if t.owner != nil {
				decl = t.owner.obj.name
			}
			return JoinList([]string{decl, cc.name}), nil
		case "caller":
			if cc.caller == nil {
				return "", ooErr("TCL OO NO_CONTEXT", "no caller context")
			}
			cm := cc.caller.chain[cc.caller.idx]
			decl := cc.caller.obj.name
			if cm.owner != nil {
				decl = cm.owner.obj.name
			}
			return JoinList([]string{decl, cc.caller.obj.name, cc.caller.name}), nil
		case "next":
			if cc.idx+1 >= len(cc.chain) {
				return "", nil
			}
			n := cc.chain[cc.idx+1]
			decl := ""
			if n.owner != nil {
				decl = n.owner.obj.name
			}
			return JoinList([]string{decl, n.name}), nil
		case "call":
			name := cc.name
			return JoinList([]string{in.callElements(cc.chain, cc.nfilters, name, cc.unknown), strconv.Itoa(cc.idx)}), nil
		}
		return "", nil
	})
	next := func(in *Interp, c *Call) (string, error) {
		cc, err := need(in, c.Args[0])
		if err != nil {
			return "", err
		}
		if cc.idx+1 >= len(cc.chain) || (cc.obj.dead && cc.name != "<destructor>") {
			what := "method"
			switch cc.name {
			case "<constructor>":
				what = "constructor"
			case "<destructor>":
				what = "destructor"
			}
			return "", ooErr("TCL OO NOTHING_NEXT", "no next %s implementation", what)
		}
		nc := *cc
		nc.idx++
		if cc.name == "<constructor>" && strings.HasPrefix(c.Args[0], "::") {
			// Reached through an alias or ensemble: errors name that command.
			nc.viaAlias = []string{c.Args[0]}
		}
		return in.ooRun(&nc, c.Args[1:])
	}
	reg("next", next)
	reg("nextto", func(in *Interp, c *Call) (string, error) {
		cc, err := need(in, "nextto")
		if err != nil {
			return "", err
		}
		if len(c.Args) < 2 {
			return "", wrongArgs("nextto class ?arg...?")
		}
		cl, err := in.ooFindClass(c.Args[1])
		if err != nil {
			if o, e2 := in.ooFindObject(c.Args[1]); e2 == nil && o.cls == nil {
				return "", ooErr("TCL LOOKUP CLASS "+c.Args[1], "%q is not a class", c.Args[1])
			}
			return "", err
		}
		found := false
		for i, x := range cc.chain {
			if x.owner != cl || i < cc.nfilters {
				continue
			}
			found = true
			if i > cc.idx {
				nc := *cc
				nc.idx = i
				nc.words = []string{"nextto", c.Args[1]}
				return in.ooRun(&nc, c.Args[2:])
			}
		}
		if found {
			return "", ooErr("TCL OO CLASS_NOT_REACHABLE", "method implementation by %q not reachable from here", c.Args[1])
		}
		return "", ooErr("TCL OO CLASS_NOT_THERE", "method has no non-filter implementation by %q", c.Args[1])
	})
	reg("classvariable", func(in *Interp, c *Call) (string, error) {
		cc, err := need(in, "classvariable")
		if err != nil {
			return "", err
		}
		m := cc.chain[cc.idx]
		if m.owner == nil {
			return "", ooErr("TCL OO MISSING_CLASS", "method not defined by a class")
		}
		for _, n := range c.Args[1:] {
			v := m.owner.obj.ns.vars[n]
			if v == nil {
				v = &variable{}
				m.owner.obj.ns.vars[n] = v
			}
			in.cur.vars[n] = v
			v.nlinks++
			in.cur.markLink(n)
		}
		return "", nil
	})
	mymethod := func(in *Interp, c *Call) (string, error) {
		cc, err := need(in, c.Args[0])
		if err != nil {
			return "", err
		}
		if len(c.Args) < 2 {
			return "", wrongArgs(c.Args[0] + " methodName ?arg ...?")
		}
		return JoinList(append([]string{cc.obj.ns.name + "::my"}, c.Args[1:]...)), nil
	}
	reg("mymethod", mymethod)
	reg("callback", mymethod)
	reg("link", func(in *Interp, c *Call) (string, error) {
		cc, err := need(in, "link")
		if err != nil {
			return "", err
		}
		for _, a := range c.Args[1:] {
			parts, _ := SplitList(a)
			name, v := a, a
			if len(parts) == 2 {
				name, v = parts[0], parts[1]
			}
			vn := v
			cc.obj.methods[name] = &ooMethod{name: name, public: true, ownerO: cc.obj, builtin: func(in *Interp, cc2 *ooCall, args []string) (string, error) {
				full := cc2.obj.ns.name + "::" + vn
				if len(args) == 0 {
					return in.GetVar(full)
				}
				return args[0], in.SetVar(full, args[0])
			}}
		}
		return "", nil
	})
}

var ooInfoObjectSubs = []string{"call", "class", "creationid", "definition", "filters", "forward", "isa", "methods", "methodtype", "mixins", "namespace", "properties", "variables", "vars"}
var ooInfoClassSubs = []string{"call", "constructor", "definition", "definitionnamespace", "destructor", "filters", "forward", "instances", "methods", "methodtype", "mixins", "mixinof", "properties", "subclasses", "superclasses", "variables"}

func (in *Interp) ooInfo(kind string, a []string) (string, error) {
	subs := ooInfoObjectSubs
	if kind == "class" {
		subs = ooInfoClassSubs
	}
	if len(a) > 0 && kind == "class" && a[0] != "mixinof" {
		var vis []string
		for _, s := range subs {
			if s != "mixinof" {
				vis = append(vis, s)
			}
		}
		subs = vis
	}
	if len(a) == 0 {
		return "", wrongArgs("info " + kind + " subcommand ?arg ...?")
	}
	sub, err := ensembleSub(a[0], subs)
	if err != nil {
		return "", err
	}
	a = a[1:]
	if kind == "object" {
		return in.ooInfoObject(sub, a)
	}
	return in.ooInfoClass(sub, a)
}

func methodDef(m *ooMethod) string {
	if m.proc == nil {
		return ""
	}
	var ps []string
	for _, p := range m.proc.params {
		if p.hasDef {
			ps = append(ps, JoinList([]string{p.name, p.def}))
		} else {
			ps = append(ps, p.name)
		}
	}
	return JoinList([]string{JoinList(ps), m.proc.body})
}

func (in *Interp) ooInfoObject(sub string, a []string) (string, error) {
	if sub == "isa" {
		if len(a) < 2 {
			return "", wrongArgs("info object isa category object ?arg ...?")
		}
		kinds := []string{"class", "metaclass", "mixin", "object", "typeof"}
		k, err := ensembleSub(a[0], kinds)
		if err != nil {
			return "", err
		}
		cmd, _, ok := in.findCmd(a[1])
		if ok {
			cmd = in.followImport(cmd)
		}
		if !ok || cmd == nil || cmd.ooObj == nil {
			return "0", nil
		}
		o := cmd.ooObj
		switch k {
		case "object":
			return "1", nil
		case "class":
			return boolStr(o.cls != nil), nil
		case "metaclass":
			if o.cls == nil {
				return "0", nil
			}
			for _, c := range expandClass(o.cls) {
				if c == in.oo.class {
					return "1", nil
				}
			}
			return "0", nil
		case "mixin":
			if len(a) != 3 {
				return "", wrongArgs("info object isa mixin object class")
			}
			cl, err := in.ooFindClass(a[2])
			if err != nil {
				return "0", nil
			}
			for _, m := range o.mixins {
				for _, c := range expandClass(m) {
					if c == cl {
						return "1", nil
					}
				}
			}
			return "0", nil
		case "typeof":
			if len(a) != 3 {
				return "", wrongArgs("info object isa typeof object class")
			}
			cl, err := in.ooFindClass(a[2])
			if err != nil {
				return "0", nil
			}
			for _, c := range o.classChainOf() {
				if c == cl {
					return "1", nil
				}
			}
			return "0", nil
		}
	}
	if sub == "call" && len(a) != 2 {
		return "", wrongArgs("info object call objName methodName")
	}
	if len(a) < 1 {
		return "", wrongArgs("info object " + sub + " objName")
	}
	o, err := in.ooFindObject(a[0])
	if err != nil {
		return "", err
	}
	switch sub {
	case "class":
		if len(a) == 2 {
			cl, err := in.ooFindClass(a[1])
			if err != nil {
				return "", err
			}
			for _, c := range o.classChainOf() {
				if c == cl {
					return "1", nil
				}
			}
			return "0", nil
		}
		return o.class.obj.name, nil
	case "namespace":
		return o.ns.name, nil
	case "creationid":
		if len(a) != 1 {
			return "", wrongArgs("info object creationid objName")
		}
		return strconv.Itoa(o.id), nil
	case "properties":
		return "", nil
	case "filters":
		return JoinList(o.filters), nil
	case "mixins":
		var out []string
		for _, m := range o.mixins {
			out = append(out, m.obj.name)
		}
		return JoinList(out), nil
	case "methods":
		all, scopes, err := ooMethodOptions(a[1:])
		if err != nil {
			return "", err
		}
		return JoinList(o.listMethods(all, scopes)), nil
	case "variables":
		if len(a) > 1 && a[1] == "-private" {
			return JoinList(o.privVars), nil
		}
		return JoinList(o.vars), nil
	case "vars":
		var out []string
		for n, v := range o.ns.vars {
			if v.defined || v.isArray {
				if len(a) < 2 || globMatch(a[1], n, false) {
					out = append(out, n)
				}
			}
		}
		sort.Strings(out)
		return JoinList(out), nil
	case "methodtype", "definition", "forward":
		if len(a) != 2 {
			return "", wrongArgs("info object " + sub + " objName methodName")
		}
		ch := o.methodChain(a[1])
		if len(ch) == 0 {
			return "", ooErr("TCL LOOKUP METHOD "+a[1], "unknown method %q", a[1])
		}
		return in.methodInfo(sub, ch[0], a[1])
	case "call":
		if len(a) != 2 {
			return "", wrongArgs("info object call objName methodName")
		}
		chain, nf, unk := in.ooBuildChain(o, a[1], false, false)
		return in.callElements(chain, nf, a[1], unk), nil
	}
	return "", nil
}

func (in *Interp) methodInfo(sub string, m *ooMethod, name string) (string, error) {
	switch sub {
	case "methodtype":
		if m.forward != nil {
			return "forward", nil
		}
		return "method", nil
	case "forward":
		if m.forward == nil {
			return "", ooErr("TCL LOOKUP METHOD "+name, "method %q is not a forwarder", name)
		}
		return JoinList(m.forward), nil
	}
	if m.proc == nil {
		return "", ooErr("TCL LOOKUP METHOD "+name, "definition not available for this kind of method")
	}
	return methodDef(m), nil
}

func (in *Interp) ooInfoClass(sub string, a []string) (string, error) {
	if sub == "call" && len(a) != 2 {
		return "", wrongArgs("info class call className methodName")
	}
	if len(a) < 1 {
		return "", wrongArgs("info class " + sub + " className")
	}
	cl, err := in.ooFindClass(a[0])
	if err != nil {
		if o, e2 := in.ooFindObject(a[0]); e2 == nil && o.cls == nil {
			return "", ooErr("TCL LOOKUP CLASS "+a[0], "%q is not a class", a[0])
		}
		return "", err
	}
	names := func(l []*ooClass) string {
		var out []string
		for _, c := range l {
			out = append(out, c.obj.name)
		}
		return JoinList(out)
	}
	switch sub {
	case "superclasses":
		return names(cl.supers), nil
	case "subclasses":
		var out []string
		for _, s := range cl.subs {
			if len(a) < 2 || globMatch(a[1], s.obj.name, false) {
				out = append(out, s.obj.name)
			}
		}
		return JoinList(out), nil
	case "definitionnamespace":
		if len(a) < 1 || len(a) > 2 {
			return "", wrongArgs("info class definitionnamespace className ?kind?")
		}
		inst := false
		if len(a) == 2 {
			switch a[1] {
			case "-class":
			case "-instance":
				inst = true
			default:
				return "", ooErr("TCL LOOKUP INDEX kind", "bad kind %q: must be -class or -instance", a[1])
			}
		}
		ns := cl.defClass
		if inst {
			ns = cl.defInst
		}
		if ns == nil || ns == in.globalNS {
			return "", nil
		}
		return ns.name, nil
	case "mixins":
		return names(cl.mixins), nil
	case "mixinof":
		return names(cl.mixinOf), nil
	case "filters":
		return JoinList(cl.filters), nil
	case "instances":
		var out []string
		for _, o := range cl.instances {
			if len(a) < 2 || globMatch(a[1], o.name, false) {
				out = append(out, o.name)
			}
		}
		return JoinList(out), nil
	case "variables":
		if len(a) > 1 && a[1] == "-private" {
			return JoinList(cl.privVars), nil
		}
		return JoinList(cl.vars), nil
	case "constructor":
		if cl.ctor == nil {
			return "", nil
		}
		return methodDef(cl.ctor), nil
	case "destructor":
		if cl.dtor == nil {
			return "", nil
		}
		return methodDef(cl.dtor), nil
	case "methods":
		all, scopes, err := ooMethodOptions(a[1:])
		if err != nil {
			return "", err
		}
		return JoinList(cl.listMethods(all, scopes)), nil
	case "methodtype", "definition", "forward":
		if len(a) != 2 {
			return "", wrongArgs("info class " + sub + " className methodName")
		}
		m := cl.methods[a[1]]
		if m == nil {
			return "", ooErr("TCL LOOKUP METHOD "+a[1], "unknown method %q", a[1])
		}
		return in.methodInfo(sub, m, a[1])
	case "call":
		if len(a) != 2 {
			return "", wrongArgs("info class call className methodName")
		}
		fake := &ooObject{class: cl, methods: map[string]*ooMethod{}}
		chain, nf, unk := in.ooBuildChain(fake, a[1], false, false)
		return in.callElements(chain, nf, a[1], unk), nil
	}
	return "", nil
}

const (
	scopePublic = iota
	scopeUnexported
	scopePrivate
)

func (m *ooMethod) scope() int {
	switch {
	case m.private:
		return scopePrivate
	case m.public:
		return scopePublic
	}
	return scopeUnexported
}

// ooMethodOptions reads the options of "info object methods" and
// "info class methods": -all, -private and -scope.
func ooMethodOptions(opts []string) (all bool, scopes map[int]bool, err error) {
	scopes = map[int]bool{scopePublic: true}
	for i := 0; i < len(opts); i++ {
		switch opts[i] {
		case "-all":
			all = true
		case "-private":
			scopes = map[int]bool{scopePublic: true, scopeUnexported: true}
		case "-scope":
			if i+1 >= len(opts) {
				return false, nil, errorf("missing argument to -scope")
			}
			i++
			s, e := ensembleSub(opts[i], []string{"private", "public", "unexported"})
			if e != nil {
				return false, nil, ooErr("TCL LOOKUP INDEX scope", "bad scope %q: must be private, public, or unexported", opts[i])
			}
			switch s {
			case "public":
				scopes = map[int]bool{scopePublic: true}
			case "unexported":
				scopes = map[int]bool{scopeUnexported: true}
			case "private":
				scopes = map[int]bool{scopePrivate: true}
			}
		default:
			return false, nil, ooErr("TCL LOOKUP INDEX option", "bad option %q: must be -all, -private, or -scope", opts[i])
		}
	}
	return all, scopes, nil
}

// pick lists the methods of the given levels whose first definition has one
// of the wanted scopes.
func pickMethods(levels []map[string]*ooMethod, scopes map[int]bool) []string {
	seen := map[string]bool{}
	var out []string
	for _, ms := range levels {
		for n, m := range ms {
			if m.placeholder || seen[n] {
				continue
			}
			seen[n] = true
			if scopes[m.scope()] {
				out = append(out, n)
			}
		}
	}
	sort.Strings(out)
	return out
}

func (o *ooObject) listMethods(all bool, scopes map[int]bool) []string {
	if !all {
		return pickMethods([]map[string]*ooMethod{o.methods}, scopes)
	}
	var levels []map[string]*ooMethod
	for _, m := range o.mixins {
		for _, c := range expandClass(m) {
			levels = append(levels, c.methods)
		}
	}
	levels = append(levels, o.methods)
	for _, c := range o.classChainOf() {
		levels = append(levels, c.methods)
	}
	return pickMethods(levels, scopes)
}

func (cl *ooClass) listMethods(all bool, scopes map[int]bool) []string {
	if !all {
		return pickMethods([]map[string]*ooMethod{cl.methods}, scopes)
	}
	var levels []map[string]*ooMethod
	for _, c := range expandClass(cl) {
		levels = append(levels, c.methods)
	}
	return pickMethods(levels, scopes)
}
