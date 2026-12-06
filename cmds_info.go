package tickle

import (
	"os"
	"sort"
	"strconv"
	"strings"
)

var infoSubs = []string{"args", "body", "class", "cmdcount", "commands", "complete",
	"coroutine", "default", "errorstack", "exists", "frame", "functions", "globals", "hostname",
	"level", "library", "loaded", "locals", "nameofexecutable", "object", "patchlevel", "procs", "script",
	"sharedlibextension", "tclversion", "vars"}

func cmdInfo(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgs("info subcommand ?arg ...?")
	}
	sub, err := matchWord(c.Args[1], infoSubs, "subcommand", true)
	if err != nil {
		if e, ok := err.(*Exception); ok {
			e.Value = strings.Replace(e.Value, "bad subcommand", "unknown or ambiguous subcommand", 1)
			e.Value = strings.Replace(e.Value, "ambiguous subcommand", "unknown or ambiguous subcommand", 1)
			e.Value = strings.Replace(e.Value, "unknown or unknown or", "unknown or", 1)
		}
		return "", err
	}
	if sub == "cmdtype" && in.cs().safe {
		return "", errorf("not allowed to invoke subcommand cmdtype of info")
	}
	a := c.Args[2:]
	args := func(min, max int, usage string) error {
		if len(a) < min || len(a) > max {
			return wrongArgs("info " + sub + usage)
		}
		return nil
	}
	switch sub {
	case "exists":
		if err := args(1, 1, " varName"); err != nil {
			return "", err
		}
		return boolStr(in.VarExists(a[0])), nil
	case "args", "body":
		if err := args(1, 1, " procname"); err != nil {
			return "", err
		}
		p, err := in.findProc(a[0])
		if err != nil {
			return "", err
		}
		if sub == "body" {
			return p.body, nil
		}
		names := make([]string, len(p.params))
		for i, pr := range p.params {
			names[i] = pr.name
		}
		return JoinList(names), nil
	case "default":
		if err := args(3, 3, " procname arg varname"); err != nil {
			return "", err
		}
		p, err := in.findProc(a[0])
		if err != nil {
			return "", err
		}
		for _, pr := range p.params {
			if pr.name == a[1] {
				val, has := "", false
				if pr.hasDef {
					val, has = pr.def, true
				}
				if err := in.SetVar(a[2], val); err != nil {
					return "", err
				}
				return boolStr(has), nil
			}
		}
		e := errorf("procedure %q doesn't have an argument %q", a[0], a[1])
		e.ErrorCode = "TCL LOOKUP ARGUMENT " + a[1]
		return "", e
	case "cmdcount":
		if err := args(0, 0, ""); err != nil {
			return "", err
		}
		return strconv.Itoa(in.cmdCount), nil
	case "cmdtype":
		if err := args(1, 1, " commandName"); err != nil {
			return "", err
		}
		cmd, _, ok := in.findCmd(a[0])
		if !ok {
			e := errorf("unknown command %q", a[0])
			e.ErrorCode = "TCL LOOKUP COMMAND " + a[0]
			return "", e
		}
		switch {
		case cmd.coro != nil:
			return "coroutine", nil
		case cmd.ooKind != "":
			return cmd.ooKind, nil
		case cmd.origin != "":
			return "import", nil
		case cmd.proc != nil:
			return "proc", nil
		case cmd.alias != nil:
			return "alias", nil
		case cmd.ensemble != nil:
			return "ensemble", nil
		}
		return "native", nil
	case "commands", "procs":
		if err := args(0, 1, " ?pattern?"); err != nil {
			return "", err
		}
		return in.infoCommands(a, sub == "procs"), nil
	case "complete":
		if err := args(1, 1, " command"); err != nil {
			return "", err
		}
		return boolStr(commandComplete(a[0])), nil
	case "constant":
		if err := args(1, 1, " varName"); err != nil {
			return "", err
		}
		name, idx, elem := splitVarName(a[0])
		v := in.lookup(name, false)
		if v == nil {
			return "0", nil
		}
		if elem {
			return boolStr(v.consts[idx]), nil
		}
		return boolStr(v.isConst), nil
	case "consts":
		if err := args(0, 1, " ?pattern?"); err != nil {
			return "", err
		}
		return in.infoVars(a, func(v *variable) bool { return v.isConst }), nil
	case "vars":
		if err := args(0, 1, " ?pattern?"); err != nil {
			return "", err
		}
		return in.infoVars(a, nil), nil
	case "locals":
		if err := args(0, 1, " ?pattern?"); err != nil {
			return "", err
		}
		if in.cur.procName == "" {
			return "", nil
		}
		return in.infoVars(a, func(v *variable) bool { return v.home == in.cur }), nil
	case "globals":
		if err := args(0, 1, " ?pattern?"); err != nil {
			return "", err
		}
		var out []string
		pat := ""
		if len(a) > 0 {
			pat = a[0]
			if strings.HasPrefix(pat, "::") {
				pat = strings.TrimLeft(pat, ":")
			}
		}
		for n, v := range in.globalNS.vars {
			if (v.defined || v.isArray) && (len(a) == 0 || globMatch(pat, n, false)) {
				out = append(out, n)
			}
		}
		sort.Strings(out)
		return JoinList(out), nil
	case "functions":
		if err := args(0, 1, " ?pattern?"); err != nil {
			return "", err
		}
		seen := map[string]bool{}
		var out []string
		for _, p := range []string{in.cur.ns.prefix() + "tcl::mathfunc::", "tcl::mathfunc::"} {
			for _, n := range in.Commands() {
				if strings.HasPrefix(n, p) && !strings.Contains(n[len(p):], "::") {
					f := n[len(p):]
					if !seen[f] && (len(a) == 0 || globMatch(a[0], f, false)) {
						seen[f] = true
						out = append(out, f)
					}
				}
			}
		}
		sort.Strings(out)
		return JoinList(out), nil
	case "hostname":
		if err := args(0, 0, ""); err != nil {
			return "", err
		}
		h, err := os.Hostname()
		if err != nil {
			e := errorf("unable to determine name of host")
			e.ErrorCode = "TCL OPERATION HOSTNAME UNKNOWN"
			return "", e
		}
		return h, nil
	case "level":
		return in.infoLevel(a)
	case "library":
		if err := args(0, 0, ""); err != nil {
			return "", err
		}
		s, ok, _ := in.readVar("::tcl_library", false)
		if !ok {
			e := errorf("no library has been specified for Tcl")
			e.ErrorCode = "TCL LOOKUP VARIABLE tcl_library"
			return "", e
		}
		return s, nil
	case "loaded":
		if err := args(0, 2, " ?interp? ?prefix?"); err != nil {
			return "", err
		}
		if len(a) > 0 && a[0] != "" {
			e := errorf("could not find interpreter %q", a[0])
			e.ErrorCode = "TCL LOOKUP INTERP " + a[0]
			return "", e
		}
		return "", nil
	case "nameofexecutable":
		if err := args(0, 0, ""); err != nil {
			return "", err
		}
		return "/usr/bin/tclsh", nil
	case "patchlevel", "tclversion":
		if err := args(0, 0, ""); err != nil {
			return "", err
		}
		v := "::tcl_patchLevel"
		if sub == "tclversion" {
			v = "::tcl_version"
		}
		s, ok, _ := in.readVar(v, true)
		if !ok {
			return "", in.noSuchVar(strings.TrimPrefix(v, "::"), "read")
		}
		return s, nil
	case "script":
		if err := args(0, 1, " ?filename?"); err != nil {
			return "", err
		}
		if len(a) == 1 {
			in.scriptFile = a[0]
		}
		return in.scriptFile, nil
	case "sharedlibextension":
		if err := args(0, 0, ""); err != nil {
			return "", err
		}
		return ".dylib", nil
	case "errorstack":
		if err := args(0, 1, " ?interp?"); err != nil {
			return "", err
		}
		return JoinList(in.errorStack), nil
	case "frame":
		return in.infoFrame(a)
	case "coroutine":
		if err := args(0, 0, ""); err != nil {
			return "", err
		}
		if in.curCoro == nil {
			return "", nil
		}
		if cur, ok := in.cmds[in.curCoro.key]; !ok || cur.coro != in.curCoro {
			return "", nil
		}
		return "::" + in.curCoro.key, nil
	case "class", "object":
		if len(a) >= 0 {
			return in.ooInfo(sub, a)
		}
		return "", errorf("invalid command name %q", "oo::"+sub)
	}
	return "", nil
}

func (in *Interp) findProc(name string) (*procDef, error) {
	cmd, _, ok := in.findCmd(name)
	if ok {
		cmd = in.followImport(cmd)
	}
	if !ok || cmd == nil || cmd.proc == nil {
		e := errorf("%q isn't a procedure", name)
		e.ErrorCode = "TCL LOOKUP PROCEDURE " + name
		return nil, e
	}
	return cmd.proc, nil
}

// nsForPattern splits an info pattern into the namespace to list and the
// pattern within it. specific says the pattern named a namespace.
func (in *Interp) nsForPattern(pat string) (*namespace, string, bool) {
	qual, tail, q := splitQualified(pat)
	if !q {
		return in.cur.ns, pat, false
	}
	var ns *namespace
	if qual == "" {
		ns = in.globalNS
	} else {
		ns = in.findNS(qual, false)
	}
	return ns, tail, true
}

// commandsIn returns the commands directly in a namespace, by key.
func (in *Interp) commandsIn(ns *namespace) map[string]*command {
	out := map[string]*command{}
	p := ns.prefix()
	for k, cmd := range in.cmds {
		if !strings.HasPrefix(k, p) || strings.HasPrefix(k, "\x00") {
			continue
		}
		rest := k[len(p):]
		if strings.Contains(rest, "::") {
			continue
		}
		out[rest] = cmd
	}
	return out
}

func (in *Interp) infoCommands(a []string, procsOnly bool) string {
	ns, simple, specific := in.nsForPattern(map[bool]string{true: "*", false: ""}[len(a) == 0] + firstOr(a))
	if len(a) == 0 {
		ns, simple, specific = in.cur.ns, "*", false
	}
	if ns == nil {
		return ""
	}
	isProc := func(c *command) bool {
		if c.proc != nil {
			return true
		}
		if c.origin != "" {
			if o := in.followImport(c); o != nil {
				return o.proc != nil
			}
		}
		return false
	}
	seen := map[string]bool{}
	var out []string
	add := func(n *namespace, honourProcs bool) {
		cm := in.commandsIn(n)
		names := make([]string, 0, len(cm))
		for name := range cm {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			cmd := cm[name]
			if !globMatch(simple, name, false) || seen[name] {
				continue
			}
			if procsOnly && !isProc(cmd) {
				continue
			}
			seen[name] = true
			if specific {
				out = append(out, "::"+n.prefix()+name)
			} else {
				out = append(out, name)
			}
		}
	}
	add(ns, true)
	if !procsOnly && !specific {
		for _, pn := range ns.path {
			if !pn.dead {
				add(pn, false)
			}
		}
		if ns != in.globalNS {
			add(in.globalNS, false)
		}
	}
	return JoinList(out)
}

func firstOr(a []string) string {
	if len(a) > 0 {
		return a[0]
	}
	return ""
}

// infoVars lists variables for info vars, locals and consts.
func (in *Interp) infoVars(a []string, keep func(*variable) bool) string {
	vars := in.cur.vars
	pat, prefix := "*", ""
	if len(a) == 1 {
		pat = a[0]
		if qual, tail, q := splitQualified(a[0]); q {
			var ns *namespace
			if qual == "" {
				ns = in.globalNS
			} else {
				ns = in.findNS(qual, false)
			}
			if ns == nil {
				return ""
			}
			vars, pat = ns.vars, tail
			prefix = ns.name
			if ns.parent != nil {
				prefix += "::"
			}
		}
	}
	var out []string
	for n, v := range vars {
		linked := prefix == "" && len(a) == 0 && in.cur.links[n] && keep == nil
		if !(v.defined || v.isArray || v.declared || v.linkArr != nil || linked) || !globMatch(pat, n, false) {
			continue
		}
		if keep != nil && !keep(v) {
			continue
		}
		out = append(out, prefix+n)
	}
	if prefix == "" && keep == nil && in.cur.nsFrame && in.cur.ns != in.globalNS && len(in.cur.order) == 0 {
		// Tcl 8.6 (before TIP 278) also lists global variables that a
		// namespace-level reference would resolve to.
		have := map[string]bool{}
		for _, n := range out {
			have[n] = true
		}
		for n, v := range in.globalNS.vars {
			if !have[n] && varPresent(v) && globMatch(pat, n, false) {
				out = append(out, n)
			}
		}
	}
	sort.Strings(out)
	if len(in.cur.order) > 0 && prefix == "" && len(a) == 0 {
		// A procedure's arguments come first, in the order declared.
		have := map[string]bool{}
		for _, n := range out {
			have[n] = true
		}
		var first []string
		done := map[string]bool{}
		for _, n := range in.cur.order {
			if have[n] && !done[n] {
				first = append(first, n)
				done[n] = true
			}
		}
		for _, n := range out {
			if !done[n] {
				first = append(first, n)
			}
		}
		out = first
	}
	return JoinList(out)
}

func (in *Interp) infoLevel(a []string) (string, error) {
	if len(a) == 0 {
		return strconv.Itoa(in.cur.level), nil
	}
	if len(a) > 1 {
		return "", wrongArgs("info level ?number?")
	}
	n, ok := parseNumber(a[0])
	if !ok || !n.isInt() || !n.big().IsInt64() {
		return "", expectedInt(a[0])
	}
	level := int(n.big().Int64())
	bad := func() error {
		e := errorf("bad level %q", a[0])
		e.ErrorCode = "TCL LOOKUP LEVEL " + a[0]
		return e
	}
	if level <= 0 {
		if in.cur.level == 0 {
			return "", bad()
		}
		level += in.cur.level
	}
	for f := in.cur; f != nil && f.level > 0; f = f.caller {
		if f.level == level {
			return JoinList(f.args), nil
		}
	}
	return "", bad()
}
