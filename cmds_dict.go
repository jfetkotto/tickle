package tickle

import (
	"fmt"
	"strconv"
	"strings"
)

// dict is an insertion ordered dictionary read from a Tcl list.
type dict struct {
	keys []string
	vals map[string]string
}

func newDict() *dict { return &dict{vals: map[string]string{}} }

// dictErr is a malformed dictionary error with Tcl's code.
func dictErr(msg, code string) error {
	e := errorf("%s", msg)
	e.ErrorCode = "TCL VALUE DICTIONARY" + code
	return e
}

func parseDict(s string) (*dict, error) {
	l, err := SplitList(s)
	if err != nil {
		if e, ok := err.(*Exception); ok {
			switch {
			case strings.HasPrefix(e.Value, "unmatched open brace"):
				return nil, dictErr("unmatched open brace in dict", " BRACE")
			case strings.HasPrefix(e.Value, "unmatched open quote"):
				return nil, dictErr("unmatched open quote in dict", " QUOTE")
			case strings.HasPrefix(e.Value, "list element in"):
				return nil, dictErr("dict"+strings.TrimPrefix(e.Value, "list"), " JUNK")
			}
		}
		return nil, err
	}
	if len(l)%2 != 0 {
		return nil, dictErr("missing value to go with key", "")
	}
	d := newDict()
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

func (d *dict) remove(k string) bool {
	if _, ok := d.vals[k]; !ok {
		return false
	}
	delete(d.vals, k)
	for i, kk := range d.keys {
		if kk == k {
			d.keys = append(d.keys[:i:i], d.keys[i+1:]...)
			break
		}
	}
	return true
}

func (d *dict) String() string {
	var l []string
	for _, k := range d.keys {
		l = append(l, k, d.vals[k])
	}
	return JoinList(l)
}

var dictSubs = []string{"append", "create", "exists", "filter", "for", "get", "getdef", "getwithdefault",
	"incr", "info", "keys", "lappend", "map", "merge", "remove", "replace", "set", "size", "unset",
	"update", "values", "with"}

func registerDict(in *Interp) {
	in.Register("dict", cmdDict)
	in.Register("array", cmdArray)
	for _, sub := range dictSubs {
		sub := sub
		in.Register("::tcl::dict::"+sub, func(in *Interp, c *Call) (string, error) {
			return dictCmd(in, c, sub, 1)
		})
	}
}

func notKnown(k string) error {
	e := errorf("key %q not known in dictionary", k)
	e.ErrorCode = "TCL LOOKUP DICT " + QuoteElement(k, false)
	return e
}

// dictGetPath walks keys into nested dicts and returns the innermost value.
// A missing key is reported as ok false with the key in miss.
func dictGetPath(s string, keys []string) (val string, ok bool, miss string, err error) {
	cur := s
	for _, k := range keys {
		d, err := parseDict(cur)
		if err != nil {
			return "", false, "", err
		}
		v, ok := d.vals[k]
		if !ok {
			return "", false, k, nil
		}
		cur = v
	}
	return cur, true, "", nil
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
		return "", notKnown(keys[0])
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
	sub, err := ensembleSub(c.Args[1], dictSubs)
	if err != nil {
		return "", err
	}
	return dictCmd(in, c, sub, 2)
}

// curDictVar reads a dictionary variable, treating a missing one as empty
// when create is set.
func (in *Interp) curDictVar(name string, create bool) (string, error) {
	if create {
		if v, err := in.GetVar(name); err == nil {
			return v, nil
		}
		return "", nil
	}
	return in.GetVar(name)
}

// dictBody runs the script at word i of the call and adds the context line
// for errors.
func (in *Interp) dictBody(c *Call, i int, what, kind string) (string, error) {
	r, err := in.evalBody(c, i)
	if e, ok := err.(*Exception); ok && e.Code == CodeError {
		addContext(err, "%q "+kind+" line %d", what, e.Line)
	}
	return r, err
}

// dictCmd runs one dict subcommand. off is the index in c.Args of the first
// word after the subcommand name.
func dictCmd(in *Interp, c *Call, sub string, off int) (string, error) {
	a := c.Args[off:]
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
		d := newDict()
		for i := 0; i < len(a); i += 2 {
			d.set(a[i], a[i+1])
		}
		return d.String(), nil
	case "get":
		if err := need(1, -1, "dictionary ?key ...?"); err != nil {
			return "", err
		}
		v, ok, miss, err := dictGetPath(a[0], a[1:])
		if err != nil {
			return "", err
		}
		if !ok {
			return "", notKnown(miss)
		}
		if len(a) == 1 {
			d, err := parseDict(v)
			if err != nil {
				return "", err
			}
			return d.String(), nil
		}
		return v, nil
	case "exists":
		if err := need(2, -1, "dictionary key ?key ...?"); err != nil {
			return "", err
		}
		_, ok, _, err := dictGetPath(a[0], a[1:])
		return boolStr(err == nil && ok), nil
	case "set":
		if err := need(3, -1, "dictVarName key ?key ...? value"); err != nil {
			return "", err
		}
		cur, err := in.curDictVar(a[0], true)
		if err != nil {
			return "", err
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
		cur, err := in.curDictVar(a[0], true)
		if err != nil {
			return "", err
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
			if sub == "keys" {
				if len(a) == 1 || globMatch(a[1], k, false) {
					out = append(out, k)
				}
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
	case "info":
		if err := need(1, 1, "dictionary"); err != nil {
			return "", err
		}
		d, err := parseDict(a[0])
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%d entries in table, %d buckets\n", len(d.keys), 4), nil
	case "merge":
		if len(a) == 1 {
			if _, err := parseDict(a[0]); err != nil {
				return "", err
			}
			return a[0], nil
		}
		if len(a) == 2 {
			d1, err := parseDict(a[0])
			if err != nil {
				return "", err
			}
			d2, err := parseDict(a[1])
			if err != nil {
				return "", err
			}
			if len(d2.keys) == 0 {
				return a[0], nil
			}
			if len(d1.keys) == 0 {
				return a[1], nil
			}
		}
		out := newDict()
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
		removed := false
		for _, k := range a[1:] {
			if d.remove(k) {
				removed = true
			}
		}
		if len(a) > 1 && !removed {
			return a[0], nil
		}
		return d.String(), nil
	case "append", "lappend", "incr":
		usage := "dictVarName key ?value ...?"
		if sub == "incr" {
			usage = "dictVarName key ?increment?"
		}
		max := -1
		if sub == "incr" {
			max = 3
		}
		if err := need(2, max, usage); err != nil {
			return "", err
		}
		cur, err := in.curDictVar(a[0], true)
		if err != nil {
			return "", err
		}
		d, err := parseDict(cur)
		if err != nil {
			return "", err
		}
		old, had := d.vals[a[1]]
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
		if err := need(3, 3, "{keyVarName valueVarName} dictionary script"); err != nil {
			return "", err
		}
		vars, err := SplitList(a[0])
		if err != nil {
			return "", err
		}
		if len(vars) != 2 {
			return "", errorf("must have exactly two variable names")
		}
		d, err := parseDict(a[1])
		if err != nil {
			return "", err
		}
		out := newDict()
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
			r, err := in.dictBody(c, off+2, "dict "+sub, "body")
			if err != nil {
				if e, ok := err.(*Exception); ok {
					if e.Code == CodeBreak {
						if sub == "map" {
							out = newDict()
						}
						break
					}
					if e.Code == CodeContinue {
						continue
					}
				}
				return "", err
			}
			if sub == "map" {
				out.set(k, r)
			}
		}
		if sub == "map" {
			return out.String(), nil
		}
		return "", nil
	case "filter":
		if err := need(2, -1, "dictionary filterType ?arg ...?"); err != nil {
			return "", err
		}
		typ, err := matchWord(a[1], []string{"key", "script", "value"}, "filterType", false)
		if err != nil {
			return "", err
		}
		out := newDict()
		if typ == "script" {
			if len(a) != 4 {
				return "", wrongArgs("dict filter dictionary script {keyVarName valueVarName} filterScript")
			}
			vars, err := SplitList(a[2])
			if err != nil {
				return "", err
			}
			if len(vars) != 2 {
				return "", errorf("must have exactly two variable names")
			}
			d, err := parseDict(a[0])
			if err != nil {
				return "", err
			}
			for _, k := range d.keys {
				if err := in.SetVar(vars[0], k); err != nil {
					return "", err
				}
				if err := in.SetVar(vars[1], d.vals[k]); err != nil {
					return "", err
				}
				r, err := in.dictBody(c, off+3, "dict filter", "script")
				if err != nil {
					if e, ok := err.(*Exception); ok {
						if e.Code == CodeBreak {
							break
						}
						if e.Code == CodeContinue {
							continue
						}
					}
					return "", err
				}
				b, ok := parseBool(r)
				if !ok {
					return "", badBool(r)
				}
				if b {
					out.set(k, d.vals[k])
				}
			}
			return out.String(), nil
		}
		d, err := parseDict(a[0])
		if err != nil {
			return "", err
		}
		for _, k := range d.keys {
			subj := k
			if typ == "value" {
				subj = d.vals[k]
			}
			for _, p := range a[2:] {
				if globMatch(p, subj, false) {
					out.set(k, d.vals[k])
					break
				}
			}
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
				if err := in.SetVar(a[i+1], v); err != nil {
					return "", err
				}
			} else {
				_ = in.UnsetVar(a[i+1])
			}
		}
		r, bodyErr := in.dictBody(c, len(c.Args)-1, "dict update", "body")
		if _, ok, _ := in.readVar(a[0], false); ok {
			cur, _ := in.GetVar(a[0])
			d, err := parseDict(cur)
			if err != nil {
				if bodyErr == nil {
					return "", err
				}
				return r, bodyErr
			}
			for i := 1; i+1 < len(a)-1; i += 2 {
				if in.varDefined(a[i+1]) {
					v, _ := in.GetVar(a[i+1])
					d.set(a[i], v)
				} else {
					d.remove(a[i])
				}
			}
			if err := in.SetVar(a[0], d.String()); err != nil && bodyErr == nil {
				return "", err
			}
		}
		return r, bodyErr
	case "with":
		if len(a) < 2 {
			return "", wrongArgs("dict with dictVarName ?key ...? script")
		}
		path := a[1 : len(a)-1]
		cur, err := in.GetVar(a[0])
		if err != nil {
			return "", err
		}
		inner, ok, miss, err := dictGetPath(cur, path)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", notKnown(miss)
		}
		d, err := parseDict(inner)
		if err != nil {
			return "", err
		}
		keys := append([]string{}, d.keys...)
		for _, k := range keys {
			if err := in.SetVar(k, d.vals[k]); err != nil {
				return "", err
			}
		}
		r, bodyErr := in.dictBody(c, len(c.Args)-1, "dict with", "body")
		if _, ok, _ := in.readVar(a[0], false); ok {
			finish := func() error {
				cur, err := in.GetVar(a[0])
				if err != nil {
					return err
				}
				inner, ok, miss, err := dictGetPath(cur, path)
				if err != nil {
					return err
				}
				if !ok {
					return notKnown(miss)
				}
				d, err := parseDict(inner)
				if err != nil {
					return err
				}
				for _, k := range keys {
					if in.varDefined(k) {
						v, _ := in.GetVar(k)
						d.set(k, v)
					} else {
						d.remove(k)
					}
				}
				nv, err := dictSetPath(cur, path, d.String())
				if err != nil {
					return err
				}
				return in.SetVar(a[0], nv)
			}
			if err := finish(); err != nil && bodyErr == nil {
				return "", err
			}
		}
		return r, bodyErr
	case "getdef", "getwithdefault":
		if err := need(3, -1, "dictionary ?key ...? key default"); err != nil {
			return "", err
		}
		v, ok, _, err := dictGetPath(a[0], a[1:len(a)-1])
		if err != nil {
			return "", err
		}
		if !ok {
			return a[len(a)-1], nil
		}
		return v, nil
	}
	return "", errorf("unknown or ambiguous subcommand %q", sub)
}
