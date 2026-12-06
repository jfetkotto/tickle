package tcl

import (
	"strconv"
	"strings"
)

// dict is an insertion ordered dictionary read from a Tcl list.
type dict struct {
	keys []string
	vals map[string]string
}

func parseDict(s string) (*dict, error) {
	l, err := SplitList(s)
	if err != nil {
		return nil, err
	}
	if len(l)%2 != 0 {
		return nil, errorf("missing value to go with key")
	}
	d := &dict{vals: map[string]string{}}
	for i := 0; i < len(l); i += 2 {
		d.set(l[i], l[i+1])
	}
	return d, nil
}

func (d *dict) set(k, v string) {
	if _, ok := d.vals[k]; !ok {
		d.keys = append(d.keys, k)
	}
	d.vals[k] = v
}

func (d *dict) remove(k string) {
	if _, ok := d.vals[k]; !ok {
		return
	}
	delete(d.vals, k)
	for i, kk := range d.keys {
		if kk == k {
			d.keys = append(d.keys[:i:i], d.keys[i+1:]...)
			break
		}
	}
}

func (d *dict) String() string {
	var l []string
	for _, k := range d.keys {
		l = append(l, k, d.vals[k])
	}
	return JoinList(l)
}

func registerDict(in *Interp) {
	in.Register("dict", cmdDict)
	in.Register("array", cmdArray)
}

// dictPath walks keys into nested dicts and returns the innermost dict value.
func dictGetPath(s string, keys []string) (string, bool, error) {
	cur := s
	for _, k := range keys {
		d, err := parseDict(cur)
		if err != nil {
			return "", false, err
		}
		v, ok := d.vals[k]
		if !ok {
			return "", false, nil
		}
		cur = v
	}
	return cur, true, nil
}

// dictSetPath returns s with the value at keys replaced, creating levels.
func dictSetPath(s string, keys []string, val string) (string, error) {
	if len(keys) == 0 {
		return val, nil
	}
	d, err := parseDict(s)
	if err != nil {
		return "", err
	}
	sub, err := dictSetPath(d.vals[keys[0]], keys[1:], val)
	if err != nil {
		return "", err
	}
	d.set(keys[0], sub)
	return d.String(), nil
}

func dictUnsetPath(s string, keys []string) (string, error) {
	d, err := parseDict(s)
	if err != nil {
		return "", err
	}
	if len(keys) == 1 {
		d.remove(keys[0])
		return d.String(), nil
	}
	sub, ok := d.vals[keys[0]]
	if !ok {
		return s, nil
	}
	nv, err := dictUnsetPath(sub, keys[1:])
	if err != nil {
		return "", err
	}
	d.set(keys[0], nv)
	return d.String(), nil
}

func cmdDict(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgs("dict subcommand ?arg ...?")
	}
	sub, a := c.Args[1], c.Args[2:]
	need := func(min, max int, usage string) error {
		if len(a) < min || (max >= 0 && len(a) > max) {
			return wrongArgs("dict " + sub + " " + usage)
		}
		return nil
	}
	switch sub {
	case "create":
		if len(a)%2 != 0 {
			return "", wrongArgs("dict create ?key value ...?")
		}
		d := &dict{vals: map[string]string{}}
		for i := 0; i < len(a); i += 2 {
			d.set(a[i], a[i+1])
		}
		return d.String(), nil
	case "get":
		if err := need(1, -1, "dictionary ?key ...?"); err != nil {
			return "", err
		}
		if len(a) == 1 {
			if _, err := parseDict(a[0]); err != nil {
				return "", err
			}
			return a[0], nil
		}
		v, ok, err := dictGetPath(a[0], a[1:])
		if err != nil {
			return "", err
		}
		if !ok {
			return "", &Exception{Code: CodeError, Value: "key \"" + a[len(a)-1] + "\" not known in dictionary", ErrorCode: "TCL LOOKUP DICT " + QuoteElement(a[len(a)-1], false)}
		}
		return v, nil
	case "exists":
		if err := need(2, -1, "dictionary key ?key ...?"); err != nil {
			return "", err
		}
		_, ok, err := dictGetPath(a[0], a[1:])
		if err != nil {
			return "", err
		}
		return boolStr(ok), nil
	case "set":
		if err := need(3, -1, "dictVarName key ?key ...? value"); err != nil {
			return "", err
		}
		cur := ""
		if in.varDefined(a[0]) {
			cur, _ = in.GetVar(a[0])
		}
		r, err := dictSetPath(cur, a[1:len(a)-1], a[len(a)-1])
		if err != nil {
			return "", err
		}
		return r, in.SetVar(a[0], r)
	case "unset":
		if err := need(2, -1, "dictVarName key ?key ...?"); err != nil {
			return "", err
		}
		cur := ""
		if in.varDefined(a[0]) {
			cur, _ = in.GetVar(a[0])
		}
		r, err := dictUnsetPath(cur, a[1:])
		if err != nil {
			return "", err
		}
		return r, in.SetVar(a[0], r)
	case "keys", "values":
		if err := need(1, 2, "dictionary ?pattern?"); err != nil {
			return "", err
		}
		d, err := parseDict(a[0])
		if err != nil {
			return "", err
		}
		var out []string
		for _, k := range d.keys {
			if len(a) == 2 && !globMatch(a[1], k, false) && sub == "keys" {
				continue
			}
			if sub == "keys" {
				out = append(out, k)
			} else if len(a) == 1 || globMatch(a[1], d.vals[k], false) {
				out = append(out, d.vals[k])
			}
		}
		return JoinList(out), nil
	case "size":
		if err := need(1, 1, "dictionary"); err != nil {
			return "", err
		}
		d, err := parseDict(a[0])
		if err != nil {
			return "", err
		}
		return strconv.Itoa(len(d.keys)), nil
	case "merge":
		out := &dict{vals: map[string]string{}}
		for _, s := range a {
			d, err := parseDict(s)
			if err != nil {
				return "", err
			}
			for _, k := range d.keys {
				out.set(k, d.vals[k])
			}
		}
		return out.String(), nil
	case "replace":
		if err := need(1, -1, "dictionary ?key value ...?"); err != nil {
			return "", err
		}
		if len(a)%2 != 1 {
			return "", wrongArgs("dict replace dictionary ?key value ...?")
		}
		d, err := parseDict(a[0])
		if err != nil {
			return "", err
		}
		for i := 1; i < len(a); i += 2 {
			d.set(a[i], a[i+1])
		}
		return d.String(), nil
	case "remove":
		if err := need(1, -1, "dictionary ?key ...?"); err != nil {
			return "", err
		}
		d, err := parseDict(a[0])
		if err != nil {
			return "", err
		}
		for _, k := range a[1:] {
			d.remove(k)
		}
		return d.String(), nil
	case "append", "lappend", "incr":
		if err := need(2, -1, "dictVarName key ?value ...?"); err != nil {
			return "", err
		}
		cur := ""
		if in.varDefined(a[0]) {
			cur, _ = in.GetVar(a[0])
		}
		d, err := parseDict(cur)
		if err != nil {
			return "", err
		}
		old := d.vals[a[1]]
		_, had := d.vals[a[1]]
		switch sub {
		case "append":
			d.set(a[1], old+strings.Join(a[2:], ""))
		case "lappend":
			l, err := SplitList(old)
			if err != nil {
				return "", err
			}
			d.set(a[1], JoinList(append(l, a[2:]...)))
		default:
			inc := intNum(1)
			if len(a) > 2 {
				n, ok := parseNumber(a[2])
				if !ok || !n.isInt() {
					return "", errorf("expected integer but got %q", a[2])
				}
				inc = n
			}
			base := intNum(0)
			if had {
				n, ok := parseNumber(old)
				if !ok || !n.isInt() {
					return "", errorf("expected integer but got %q", old)
				}
				base = n
			}
			d.set(a[1], arith("+", base, inc).n.String())
		}
		r := d.String()
		return r, in.SetVar(a[0], r)
	case "for", "map":
		if err := need(3, 3, "{keyVar valueVar} dictionary script"); err != nil {
			return "", err
		}
		vars, err := SplitList(a[0])
		if err != nil || len(vars) != 2 {
			return "", errorf("must have exactly two variable names")
		}
		d, err := parseDict(a[1])
		if err != nil {
			return "", err
		}
		var out []string
		for _, k := range d.keys {
			if err := in.SetVar(vars[0], k); err != nil {
				return "", err
			}
			if err := in.SetVar(vars[1], d.vals[k]); err != nil {
				return "", err
			}
			if err := in.tick(); err != nil {
				return "", err
			}
			r, err := in.evalBody(c, 4)
			if err != nil {
				if e, ok := err.(*Exception); ok {
					if e.Code == CodeError {
						addContext(err, "%q body line %d", "dict "+sub, e.Line)
					}
					if e.Code == CodeBreak {
						break
					}
					if e.Code == CodeContinue {
						continue
					}
				}
				return "", err
			}
			out = append(out, k, r)
		}
		if sub == "map" {
			return JoinList(out), nil
		}
		return "", nil
	case "filter":
		if err := need(3, -1, "dictionary filterType arg ?arg ...?"); err != nil {
			return "", err
		}
		d, err := parseDict(a[0])
		if err != nil {
			return "", err
		}
		out := &dict{vals: map[string]string{}}
		switch a[1] {
		case "key":
			for _, k := range d.keys {
				for _, p := range a[2:] {
					if globMatch(p, k, false) {
						out.set(k, d.vals[k])
						break
					}
				}
			}
		case "value":
			for _, k := range d.keys {
				for _, p := range a[2:] {
					if globMatch(p, d.vals[k], false) {
						out.set(k, d.vals[k])
						break
					}
				}
			}
		case "script":
			vars, err := SplitList(a[2])
			if err != nil || len(vars) != 2 || len(a) != 4 {
				return "", errorf("must have exactly two variable names")
			}
			for _, k := range d.keys {
				_ = in.SetVar(vars[0], k)
				_ = in.SetVar(vars[1], d.vals[k])
				r, err := in.evalBody(c, 5)
				if err != nil {
					if e, ok := err.(*Exception); ok && e.Code == CodeError {
						addContext(err, "%q script line %d", "dict filter", e.Line)
					}
					return "", err
				}
				if b, ok := parseBool(r); ok && b {
					out.set(k, d.vals[k])
				}
			}
		default:
			return "", errorf("bad filterType %q: must be key, script, or value", a[1])
		}
		return out.String(), nil
	case "update":
		if len(a) < 4 || len(a)%2 != 0 {
			return "", wrongArgs("dict update dictVarName key varName ?key varName ...? script")
		}
		cur, err := in.GetVar(a[0])
		if err != nil {
			return "", err
		}
		d, err := parseDict(cur)
		if err != nil {
			return "", err
		}
		for i := 1; i+1 < len(a)-1; i += 2 {
			if v, ok := d.vals[a[i]]; ok {
				_ = in.SetVar(a[i+1], v)
			} else {
				_ = in.UnsetVar(a[i+1])
			}
		}
		_, bodyErr := in.evalBody(c, len(c.Args)-1)
		cur, err = in.GetVar(a[0])
		if err == nil {
			d, _ = parseDict(cur)
			for i := 1; i+1 < len(a)-1; i += 2 {
				if in.varDefined(a[i+1]) {
					v, _ := in.GetVar(a[i+1])
					d.set(a[i], v)
				} else {
					d.remove(a[i])
				}
			}
			_ = in.SetVar(a[0], d.String())
		}
		return "", bodyErr
	case "with":
		if len(a) < 2 {
			return "", wrongArgs("dict with dictVarName ?key ...? script")
		}
		cur, err := in.GetVar(a[0])
		if err != nil {
			return "", err
		}
		inner, ok, err := dictGetPath(cur, a[1:len(a)-1])
		if err != nil {
			return "", err
		}
		if !ok {
			return "", errorf("key not known in dictionary")
		}
		d, err := parseDict(inner)
		if err != nil {
			return "", err
		}
		for _, k := range d.keys {
			_ = in.SetVar(k, d.vals[k])
		}
		r, bodyErr := in.evalBody(c, len(c.Args)-1)
		for _, k := range d.keys {
			if in.varDefined(k) {
				v, _ := in.GetVar(k)
				d.set(k, v)
			} else {
				d.remove(k)
			}
		}
		nv, err := dictSetPath(cur, a[1:len(a)-1], d.String())
		if err == nil {
			_ = in.SetVar(a[0], nv)
		}
		return r, bodyErr
	case "getdef", "getwithdefault":
		if err := need(3, -1, "dictionary ?key ...? key default"); err != nil {
			return "", err
		}
		v, ok, err := dictGetPath(a[0], a[1:len(a)-1])
		if err != nil {
			return "", err
		}
		if !ok {
			return a[len(a)-1], nil
		}
		return v, nil
	case "info":
		return "", nil
	}
	return "", errorf("unknown or ambiguous subcommand %q: must be append, create, exists, filter, for, get, getdef, getwithdefault, incr, info, keys, lappend, map, merge, remove, replace, set, size, unset, update, values, or with", sub)
}

func cmdArray(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 3 {
		return "", wrongArgs("array subcommand arrayName ?arg ...?")
	}
	sub, name, a := c.Args[1], c.Args[2], c.Args[3:]
	v := in.lookup(name, false)
	isArr := v != nil && v.isArray
	switch sub {
	case "exists":
		return boolStr(isArr), nil
	case "names", "get", "size":
		if !isArr {
			if sub == "size" {
				return "0", nil
			}
			return "", nil
		}
		var names []string
		for k := range v.arr {
			names = append(names, k)
		}
		sortStrings(names)
		if sub == "size" {
			return strconv.Itoa(len(names)), nil
		}
		mode := "-glob"
		pat := ""
		hasPat := false
		if len(a) > 0 {
			if strings.HasPrefix(a[0], "-") && len(a) == 2 {
				mode, pat, hasPat = a[0], a[1], true
			} else {
				pat, hasPat = a[0], true
			}
		}
		var out []string
		for _, k := range names {
			if hasPat {
				ok := false
				switch mode {
				case "-exact":
					ok = k == pat
				case "-regexp":
					re, err := compileRegexp(pat, false)
					if err != nil {
						return "", err
					}
					ok = re.MatchString(k)
				default:
					ok = globMatch(pat, k, false)
				}
				if !ok {
					continue
				}
			}
			out = append(out, k)
			if sub == "get" {
				out = append(out, v.arr[k])
			}
		}
		return JoinList(out), nil
	case "set":
		if len(a) != 1 {
			return "", wrongArgs("array set arrayName list")
		}
		l, err := SplitList(a[0])
		if err != nil {
			return "", err
		}
		if len(l)%2 != 0 {
			return "", errorf("list must have an even number of elements")
		}
		if v == nil {
			v = in.lookup(name, true)
		}
		if v.defined && !v.isConst {
			return "", errorf("can't array set %q: variable isn't array", name)
		}
		if !v.isArray && !v.defined {
			v.isArray, v.arr = true, map[string]string{}
		}
		for i := 0; i < len(l); i += 2 {
			if err := in.SetVar(name+"("+l[i]+")", l[i+1]); err != nil {
				return "", err
			}
		}
		return "", nil
	case "unset":
		if !isArr {
			return "", nil
		}
		if len(a) == 0 {
			return "", in.UnsetVar(name)
		}
		for k := range v.arr {
			if globMatch(a[0], k, false) {
				delete(v.arr, k)
			}
		}
		return "", nil
	}
	return "", errorf("unknown or ambiguous subcommand %q: must be anymore, donesearch, exists, get, names, nextelement, set, size, startsearch, statistics, or unset", sub)
}
