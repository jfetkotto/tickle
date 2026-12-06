package tickle

import (
	"github.com/jfetkotto/tickle/parse"
	"sort"
	"strconv"
	"strings"
)

// childState is what an interpreter knows about the interpreters around it
// (see the interp command).
type childState struct {
	parent   *Interp
	name     string
	children map[string]*Interp
	aliases  map[string]*aliasInfo
	safe     bool
	dead     bool
	frames   bool
	counter  int
	cmdKey   string
	hidden   map[string]*command
}

type aliasInfo struct {
	target     *Interp
	targetPath []string
	cmd        string
	args       []string
}

func (in *Interp) cs() *childState {
	if in.child == nil {
		in.child = &childState{children: map[string]*Interp{}, aliases: map[string]*aliasInfo{}}
	}
	return in.child
}

func interpErr(format string, a ...any) error {
	e := errorf(format, a...)
	e.ErrorCode = "TCL LOOKUP INTERP"
	return e
}

// pathOf resolves a list of child names, relative to in.
func (in *Interp) interpAt(path string) (*Interp, []string, error) {
	names, err := SplitList(path)
	if err != nil {
		return nil, nil, err
	}
	cur := in
	for _, n := range names {
		next, ok := cur.cs().children[n]
		if !ok || next.cs().dead {
			return nil, nil, interpErr("could not find interpreter %q", path)
		}
		cur = next
	}
	return cur, names, nil
}

func cmdInterp(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgs("interp cmd ?arg ...?")
	}
	subs := []string{"alias", "aliases", "bgerror", "cancel", "children", "create", "debug", "delete", "eval", "exists",
		"expose", "hidden", "hide", "invokehidden", "issafe", "limit", "marktrusted", "recursionlimit", "share",
		"slaves", "target", "transfer"}
	sub, err := matchWord(c.Args[1], subs, "option", true)
	if err != nil {
		return "", err
	}
	a := c.Args[2:]
	need := func(min, max int, usage string) error {
		if len(a) < min || (max >= 0 && len(a) > max) {
			return wrongArgs("interp " + sub + " " + usage)
		}
		return nil
	}
	switch sub {
	case "create":
		safe := false
		for len(a) > 0 && strings.HasPrefix(a[0], "-") {
			if a[0] == "--" {
				a = a[1:]
				break
			}
			if len(a[0]) > 1 && strings.HasPrefix("-safe", a[0]) {
				safe = true
				a = a[1:]
				continue
			}
			return "", errorf("bad option %q: must be -safe or --", a[0])
		}
		if len(a) > 1 {
			return "", wrongArgs("interp create ?-safe? ?--? ?path?")
		}
		parent, name := in, ""
		if len(a) == 1 {
			names, err := SplitList(a[0])
			if err != nil {
				return "", err
			}
			if len(names) > 0 {
				name = names[len(names)-1]
				parent, _, err = in.interpAt(JoinList(names[:len(names)-1]))
				if err != nil {
					return "", err
				}
			}
		}
		if name == "" {
			for {
				name = "interp" + strconv.Itoa(parent.cs().counter)
				parent.cs().counter++
				if _, taken := parent.cs().children[name]; !taken {
					break
				}
			}
		}
		if _, taken := parent.cs().children[name]; taken {
			return "", errorf("interpreter named %q already exists, cannot create", name)
		}
		parent.newChild(name, safe || parent.cs().safe)
		if len(a) == 1 {
			return a[0], nil
		}
		return name, nil
	case "delete":
		for _, p := range a {
			t, names, err := in.interpAt(p)
			if err != nil {
				return "", err
			}
			if len(names) == 0 || t == in {
				return "", errorf("cannot delete the current interpreter")
			}
			t.kill()
		}
		return "", nil
	case "exists":
		if err := need(1, 1, "path"); err != nil {
			return "", err
		}
		_, _, err := in.interpAt(a[0])
		return boolStr(err == nil), nil
	case "children", "slaves":
		if err := need(0, 1, "?path?"); err != nil {
			return "", err
		}
		t := in
		if len(a) == 1 {
			var err error
			if t, _, err = in.interpAt(a[0]); err != nil {
				return "", err
			}
		}
		var names []string
		for n, ch := range t.cs().children {
			if !ch.cs().dead {
				names = append(names, n)
			}
		}
		sort.Strings(names)
		return JoinList(names), nil
	case "eval":
		if err := need(2, -1, "path arg ?arg ...?"); err != nil {
			return "", err
		}
		t, _, err := in.interpAt(a[0])
		if err != nil {
			return "", err
		}
		script := a[1]
		if len(a) > 2 {
			script = concatArgs(a[1:])
		} else if w := c.Word(3); w != nil && w.Kind == parse.Braced {
			if f, ok := in.topSource(); ok {
				r, err := in.nonNRE(func() (string, error) {
					return t.evalSourceAt(f, script, w.InnerPos.Line, w.InnerPos.Character, w.Conts)
				})
				return in.childTop(t, r, err)
			}
		}
		r, err := in.nonNRE(func() (string, error) { return t.Eval(script) })
		return in.childTop(t, r, err)
	case "issafe":
		if err := need(0, 1, "?path?"); err != nil {
			return "", err
		}
		t := in
		if len(a) == 1 {
			var err error
			if t, _, err = in.interpAt(a[0]); err != nil {
				return "", err
			}
		}
		return boolStr(t.cs().safe), nil
	case "recursionlimit":
		if err := need(1, 2, "path ?newlimit?"); err != nil {
			return "", err
		}
		t, _, err := in.interpAt(a[0])
		if err != nil {
			return "", err
		}
		if len(a) == 2 {
			n, err := wideArg(a[1])
			if err != nil {
				return "", err
			}
			if n < 1 {
				return "", errorf("recursion limit must be > 0")
			}
			t.opts.MaxDepth = int(n)
		}
		return strconv.Itoa(t.opts.MaxDepth), nil
	case "debug":
		if err := need(1, 3, "path ?-frame ?bool??"); err != nil {
			return "", err
		}
		t, _, err := in.interpAt(a[0])
		if err != nil {
			return "", err
		}
		if len(a) == 3 {
			b, ok := parseBool(a[2])
			if !ok {
				return "", badBool(a[2])
			}
			t.cs().frames = b
		}
		return "-frame " + boolStr(t.cs().frames), nil
	case "alias":
		return in.interpAlias(a)
	case "aliases":
		if err := need(0, 1, "?path?"); err != nil {
			return "", err
		}
		t := in
		if len(a) == 1 {
			var err error
			if t, _, err = in.interpAt(a[0]); err != nil {
				return "", err
			}
		}
		var names []string
		for n := range t.cs().aliases {
			names = append(names, n)
		}
		sort.Strings(names)
		return JoinList(names), nil
	case "target":
		if err := need(2, 2, "path alias"); err != nil {
			return "", err
		}
		t, _, err := in.interpAt(a[0])
		if err != nil {
			return "", err
		}
		al, ok := t.cs().aliases[a[1]]
		if !ok {
			return "", errorf("alias %q in path %q not found", a[1], a[0])
		}
		return JoinList(al.targetPath), nil
	case "hide", "expose", "hidden", "invokehidden":
		return in.interpHidden(sub, a)
	case "bgerror":
		if len(a) < 1 || len(a) > 2 {
			return "", wrongArgs("interp bgerror path ?cmdPrefix?")
		}
		t, _, err := in.interpAt(a[0])
		if err != nil {
			return "", err
		}
		if len(a) == 2 {
			l, err := SplitList(a[1])
			if err != nil {
				return "", err
			}
			if len(l) == 0 {
				return "", errorf("cmdPrefix must be list of at least one element")
			}
			t.evs().bgHandler = a[1]
			if a[1] == "::tcl::Bgerror" {
				t.evs().bgHandler = ""
			}
		}
		if h := t.evs().bgHandler; h != "" {
			return h, nil
		}
		return "::tcl::Bgerror", nil
	case "marktrusted", "limit", "cancel", "share", "transfer":
		return "", nil
	}
	return "", nil
}

func (in *Interp) newChild(name string, safe bool) *Interp {
	opts := in.opts
	if left := in.opts.MaxSteps - in.steps; left > 0 {
		opts.MaxSteps = left
	}
	ch := New(opts)
	ch.cs().parent, ch.cs().name, ch.cs().safe = in, name, safe
	in.cs().children[name] = ch
	key, _ := in.defineKey("::" + strings.TrimPrefix(name, "::"))
	ch.cs().cmdKey = key
	in.cmds[key] = &command{name: name, ooKind: "interp", onDelete: func() {
		if !ch.cs().dead {
			ch.cs().cmdKey = ""
			ch.kill()
		}
	}, fn: func(_ *Interp, c *Call) (string, error) {
		if len(c.Args) < 2 {
			return "", wrongArgs(name + " cmd ?arg ...?")
		}
		sub := c.Args[1]
		words := append([]string{"interp", sub}, JoinList([]string{name}))
		if sub == "alias" && len(c.Args) >= 4 {
			// "$child alias src target ?arg ...?": the target is in the parent.
			return cmdInterp(in, &Call{Args: append(append(words, c.Args[2], ""), c.Args[3:]...)})
		}
		if sub == "eval" || sub == "alias" || sub == "aliases" || sub == "hide" || sub == "expose" || sub == "hidden" ||
			sub == "invokehidden" || sub == "issafe" || sub == "marktrusted" || sub == "limit" || sub == "bgerror" || sub == "recursionlimit" {
			// "$child sub args" is "interp sub $child args", with the
			// path relative to the parent that owns the command.
			return cmdInterp(in, &Call{Args: append(words, c.Args[2:]...)})
		}
		return "", errorf("bad option %q: must be alias, aliases, bgerror, eval, expose, hide, hidden, invokehidden, issafe, limit, marktrusted, or recursionlimit", sub)
	}}
	return ch
}

// kill deletes an interpreter and everything inside it, and the aliases that
// lead to it.
func (in *Interp) kill() {
	cs := in.cs()
	if cs.dead {
		return
	}
	cs.dead = true
	for _, ch := range cs.children {
		ch.kill()
	}
	if p := cs.parent; p != nil {
		delete(p.cs().children, cs.name)
		if cs.cmdKey != "" {
			delete(p.cmds, cs.cmdKey)
		}
	}
	for root := in; root != nil; root = root.cs().parent {
		root.dropAliasesTo(in)
		if root.cs().parent == nil {
			break
		}
	}
}

func (in *Interp) dropAliasesTo(dead *Interp) {
	for n, al := range in.cs().aliases {
		if al.target == dead {
			in.removeAlias(n)
		}
	}
	for _, ch := range in.cs().children {
		ch.dropAliasesTo(dead)
	}
}

func (in *Interp) removeAlias(name string) {
	delete(in.cs().aliases, name)
	if key, _ := in.defineKey(name); in.cmds[key] != nil && in.cmds[key].alias != nil {
		delete(in.cmds, key)
	}
}

func (in *Interp) interpAlias(a []string) (string, error) {
	if len(a) < 2 {
		return "", wrongArgs("interp alias slavePath slaveCmd ?masterPath masterCmd? ?arg ...?")
	}
	src, _, err := in.interpAt(a[0])
	if err != nil {
		return "", err
	}
	name := a[1]
	if len(a) == 2 {
		al, ok := src.cs().aliases[name]
		if !ok {
			return "", errorf("alias %q in path %q not found", name, a[0])
		}
		return JoinList(append([]string{al.cmd}, al.args...)), nil
	}
	if len(a) == 3 && a[2] == "" {
		if _, ok := src.cs().aliases[name]; !ok {
			return "", errorf("alias %q in path %q not found", name, a[0])
		}
		src.removeAlias(name)
		return "", nil
	}
	if len(a) < 4 {
		return "", wrongArgs("interp alias slavePath slaveCmd ?masterPath masterCmd? ?arg ...?")
	}
	tgt, tnames, err := in.interpAt(a[2])
	if err != nil {
		return "", err
	}
	al := &aliasInfo{target: tgt, targetPath: tnames, cmd: a[3], args: append([]string(nil), a[4:]...)}
	if _, exists := src.cs().aliases[name]; exists {
		src.removeAlias(name)
	}
	src.cs().aliases[name] = al
	key, _ := src.defineKey(name)
	src.cmds[key] = &command{name: name, alias: &aliasDef{}, fn: func(_ *Interp, c *Call) (string, error) {
		if tgt.cs().dead {
			return "", errorf("interpreter deleted")
		}
		words := append(append([]string{al.cmd}, al.args...), c.Args[1:]...)
		// The command is looked up from the global namespace.
		saved := tgt.cur
		g := *saved
		g.ns = tgt.globalNS
		tgt.cur = &g
		defer func() { tgt.cur = saved }()
		r, err := tgt.Call(words...)
		if e, ok := err.(*Exception); ok && e.Code == CodeError && e.ErrorCode == "TCL WRONGARGS" {
			rewriteWrongArgs(e, words, 1+len(al.args), c.Args[0])
		}
		return r, err
	}}
	return name, nil
}

// interpHidden implements interp hide, expose, hidden and invokehidden.
func (in *Interp) interpHidden(sub string, a []string) (string, error) {
	usage := map[string]string{"hide": "path cmdName ?hiddenCmdName?", "expose": "path hiddenCmdName ?cmdName?",
		"hidden": "path", "invokehidden": "path ?-namespace? ?-global? ?--? cmd ?arg ..?"}[sub]
	min, max := map[string]int{"hide": 2, "expose": 2, "hidden": 1, "invokehidden": 2}[sub], map[string]int{"hide": 3, "expose": 3, "hidden": 1, "invokehidden": -1}[sub]
	if len(a) < min || (max >= 0 && len(a) > max) {
		return "", wrongArgs("interp " + sub + " " + usage)
	}
	t, _, err := in.interpAt(a[0])
	if err != nil {
		return "", err
	}
	cs := t.cs()
	if cs.hidden == nil {
		cs.hidden = map[string]*command{}
	}
	switch sub {
	case "hidden":
		var names []string
		for n := range cs.hidden {
			names = append(names, n)
		}
		sort.Strings(names)
		return JoinList(names), nil
	case "hide":
		name := a[1]
		hn := name
		if len(a) == 3 {
			hn = a[2]
		}
		if strings.Contains(hn, "::") {
			return "", errorf("cannot use namespace qualifiers in hidden command token (rename)")
		}
		key := strings.TrimLeft(name, ":")
		cmd, ok := t.cmds[key]
		if !ok {
			return "", errorf("unknown command %q", name)
		}
		if _, dup := cs.hidden[hn]; dup {
			return "", errorf("hidden command named %q already exists", hn)
		}
		delete(t.cmds, key)
		cs.hidden[hn] = cmd
	case "expose":
		hn := a[1]
		name := hn
		if len(a) == 3 {
			name = a[2]
		}
		if strings.Contains(name, "::") {
			return "", errorf("cannot expose to a namespace (use expose to toplevel, then rename)")
		}
		cmd, ok := cs.hidden[hn]
		if !ok {
			return "", errorf("unknown hidden command %q", hn)
		}
		if _, dup := t.cmds[name]; dup {
			return "", errorf("exposed command %q already exists", name)
		}
		delete(cs.hidden, hn)
		t.cmds[name] = cmd
	case "invokehidden":
		rest := a[1:]
		for len(rest) > 0 && strings.HasPrefix(rest[0], "-") {
			if rest[0] == "--" {
				rest = rest[1:]
				break
			}
			if rest[0] == "-global" {
				rest = rest[1:]
				continue
			}
			if rest[0] == "-namespace" && len(rest) > 1 {
				rest = rest[2:]
				continue
			}
			break
		}
		if len(rest) == 0 {
			return "", wrongArgs("interp invokehidden " + usage)
		}
		cmd, ok := cs.hidden[rest[0]]
		if !ok {
			return "", errorf("invalid hidden command name %q", rest[0])
		}
		key := "\x00hidden:" + rest[0]
		t.cmds[key] = cmd
		defer delete(t.cmds, key)
		words := append([]string{key}, rest[1:]...)
		saved := t.cur
		t.cur = t.global
		defer func() { t.cur = saved }()
		return t.invoke(&Call{Args: words})
	}
	return "", nil
}

// childTop gives a script run in another interpreter the top-level rules of
// that interpreter: a return that reaches the top completes normally.
func (in *Interp) childTop(t *Interp, r string, err error) (string, error) {
	if t != in && t.cur == t.global {
		return t.topLevel(r, err)
	}
	return r, err
}
