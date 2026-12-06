package tickle

import (
	"fmt"
	"strconv"
	"strings"
)

// arraySearch is one search started by array startsearch or array for.
type arraySearch struct {
	id   int
	name string
	keys []string // snapshot of the element names, in order
	next int
}

var arraySubs = []string{"anymore", "default", "donesearch", "exists", "for", "get", "names",
	"nextelement", "set", "size", "startsearch", "statistics", "unset"}

func cmdArray(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgs("array subcommand ?arg ...?")
	}
	sub, err := matchWord(c.Args[1], arraySubs, "subcommand", true)
	if err != nil {
		if e, ok := err.(*Exception); ok {
			e.Value = strings.Replace(e.Value, "bad subcommand", "unknown or ambiguous subcommand", 1)
			e.Value = strings.Replace(e.Value, "ambiguous subcommand", "unknown or ambiguous subcommand", 1)
			e.Value = strings.Replace(e.Value, "unknown or unknown or", "unknown or", 1)
		}
		return "", err
	}
	a := c.Args[2:]
	use := func(usage string) error { return wrongArgs("array " + sub + " " + usage) }
	switch sub {
	case "anymore", "nextelement", "donesearch":
		if len(a) != 2 {
			return "", use("arrayName searchId")
		}
		v, name, err := in.locateArray(a[0], true)
		if err != nil {
			return "", err
		}
		s, err := findSearch(v, a[0], a[1])
		if err != nil {
			return "", err
		}
		switch sub {
		case "donesearch":
			v.dropSearch(s)
			return "", nil
		case "anymore":
			for s.next < len(s.keys) {
				if _, ok := v.arr[s.keys[s.next]]; ok {
					return "1", nil
				}
				s.next++
			}
			return "0", nil
		}
		_ = name
		for s.next < len(s.keys) {
			k := s.keys[s.next]
			s.next++
			if _, ok := v.arr[k]; ok {
				return k, nil
			}
		}
		return "", nil
	case "startsearch":
		if len(a) != 1 {
			return "", use("arrayName")
		}
		v, _, err := in.locateArray(a[0], true)
		if err != nil {
			return "", err
		}
		return v.newSearch(a[0]).name, nil
	case "exists":
		if len(a) != 1 {
			return "", use("arrayName")
		}
		v, _, err := in.locateArray(a[0], false)
		if err != nil {
			return "", err
		}
		return boolStr(v != nil && v.isArray), nil
	case "size":
		if len(a) != 1 {
			return "", use("arrayName")
		}
		v, _, err := in.locateArray(a[0], false)
		if err != nil {
			return "", err
		}
		if v == nil || !v.isArray {
			return "0", nil
		}
		return strconv.Itoa(len(v.arr)), nil
	case "statistics":
		if len(a) != 1 {
			return "", use("arrayName")
		}
		v, _, err := in.locateArray(a[0], true)
		if err != nil {
			return "", err
		}
		n := len(v.arr)
		nb := 4
		for n >= 3*nb {
			nb *= 4
		}
		counts := make([]int, nb)
		for k := range v.arr {
			var h uint32
			for i := 0; i < len(k); i++ {
				h += (h << 3) + uint32(k[i])
			}
			counts[int(h)&(nb-1)]++
		}
		hist := make([]int, 11)
		search := 0
		for _, c := range counts {
			if c > 10 {
				hist[10]++
			} else {
				hist[c]++
			}
			search += c * (c + 1) / 2
		}
		var sb strings.Builder
		fmt.Fprintf(&sb, "%d entries in table, %d buckets\n", n, nb)
		for i := 0; i < 10; i++ {
			fmt.Fprintf(&sb, "number of buckets with %d entries: %d\n", i, hist[i])
		}
		fmt.Fprintf(&sb, "number of buckets with 10 or more entries: %d\n", hist[10])
		avg := 0.0
		if n > 0 {
			avg = float64(search) / float64(n)
		}
		fmt.Fprintf(&sb, "average search distance for entry: %.1f", avg)
		return sb.String(), nil
	case "names":
		if len(a) < 1 || len(a) > 3 {
			return "", use("arrayName ?mode? ?pattern?")
		}
		v, _, err := in.locateArray(a[0], false)
		if err != nil {
			return "", err
		}
		mode := "-glob"
		if len(a) == 3 {
			mode, err = matchOption(a[1], []string{"-exact", "-glob", "-regexp"})
			if err != nil {
				return "", err
			}
		}
		if v == nil || !v.isArray {
			return "", nil
		}
		pat, hasPat := "", len(a) > 1
		if hasPat {
			pat = a[len(a)-1]
		}
		var out []string
		var re interface{ MatchString(string) bool }
		if hasPat && mode == "-regexp" {
			r, err := compileRegexp(pat, false)
			if err != nil {
				return "", err
			}
			re = r
		}
		for _, k := range v.sortedKeys() {
			if hasPat {
				ok := false
				switch mode {
				case "-exact":
					ok = k == pat
				case "-regexp":
					ok = re.MatchString(k)
				default:
					ok = globMatch(pat, k, false)
				}
				if !ok {
					continue
				}
			}
			out = append(out, k)
		}
		return JoinList(out), nil
	case "get":
		if len(a) < 1 || len(a) > 2 {
			return "", use("arrayName ?pattern?")
		}
		v, _, err := in.locateArray(a[0], false)
		if err != nil {
			return "", err
		}
		if v == nil || !v.isArray {
			return "", nil
		}
		var out []string
		epoch := v.epoch
		for _, k := range v.sortedKeys() {
			if len(a) == 2 && !globMatch(a[1], k, false) {
				continue
			}
			val, ok, err := in.readVar(a[0]+"("+k+")", true)
			if err != nil {
				return "", err
			}
			if !ok {
				if nv := in.lookup(a[0], false); nv == nil || nv.epoch != epoch {
					// A read trace unset the array.
					return "", in.noSuchVar(a[0]+"("+k+")", "read")
				}
				continue
			}
			out = append(out, k, val)
		}
		return JoinList(out), nil
	case "set":
		if len(a) != 2 {
			return "", use("arrayName list")
		}
		if _, _, err := in.locateArray(a[0], false); err != nil {
			return "", err
		}
		name, _, elem := splitVarName(a[0])
		if elem {
			if qual, _, q := splitQualified(name); q && qual != "" && in.findNS(qual, false) == nil {
				return "", errorf("can't set %q: parent namespace doesn't exist", a[0])
			}
			return "", errorf("can't set %q: variable isn't array", a[0])
		}
		if lv := in.lookup(name, false); lv != nil && lv.linkArr != nil {
			e := errorf("can't array set %q: variable isn't array", a[0])
			e.ErrorCode = "TCL WRITE ARRAY"
			return "", e
		}
		l, err := SplitList(a[1])
		if err != nil {
			return "", err
		}
		if len(l)%2 != 0 {
			e := errorf("list must have an even number of elements")
			e.ErrorCode = "TCL ARGUMENT FORMAT"
			return "", e
		}
		v := in.lookup(name, true)
		if v == nil {
			return "", errorf("can't set %q: parent namespace doesn't exist", name)
		}
		if len(l) == 0 {
			if v.isArray {
				return "", nil
			}
			if v.defined {
				e := errorf("can't array set %q: variable isn't array", a[0])
				e.ErrorCode = "TCL WRITE ARRAY"
				return "", e
			}
			v.isArray, v.arr = true, map[string]string{}
			return "", nil
		}
		for i := 0; i < len(l); i += 2 {
			if err := in.SetVar(name+"("+l[i]+")", l[i+1]); err != nil {
				return "", err
			}
		}
		return "", nil
	case "unset":
		if len(a) < 1 || len(a) > 2 {
			return "", use("arrayName ?pattern?")
		}
		v, _, err := in.locateArray(a[0], false)
		if err != nil {
			return "", err
		}
		if v == nil || !v.isArray {
			return "", nil
		}
		if len(a) == 1 {
			return "", in.UnsetVar(a[0])
		}
		for _, k := range v.sortedKeys() {
			if _, ok := v.arr[k]; !ok {
				continue
			}
			if globMatch(a[1], k, false) {
				if err := in.UnsetVar(a[0] + "(" + k + ")"); err != nil {
					return "", err
				}
			}
		}
		return "", nil
	case "default":
		if len(a) != 2 && len(a) != 3 {
			return "", wrongArgs("array default option arrayName ?value?")
		}
		op, err := matchOption(a[0], []string{"get", "set", "exists", "unset"})
		if err != nil {
			return "", err
		}
		v, _, err := in.locateArray(a[1], false)
		if err != nil {
			return "", err
		}
		notArray := func() error {
			e := errorf("%q isn't an array", a[1])
			e.ErrorCode = "TCL LOOKUP ARRAY " + a[1]
			return e
		}
		switch op {
		case "get":
			if len(a) != 2 {
				return "", wrongArgs("array default get arrayName")
			}
			if v == nil || !v.isArray {
				return "", notArray()
			}
			if !v.hasDef {
				e := errorf("array has no default value")
				e.ErrorCode = "TCL READ ARRAY DEFAULT"
				return "", e
			}
			return v.def, nil
		case "set":
			if len(a) != 3 {
				return "", wrongArgs("array default set arrayName value")
			}
			if _, _, elem := splitVarName(a[1]); elem {
				return "", errorf("can't array default set %q: variable isn't array", a[1])
			}
			v = in.lookup(a[1], true)
			if v == nil {
				return "", errorf("can't set %q: parent namespace doesn't exist", a[1])
			}
			if v.defined {
				e := errorf("can't array default set %q: variable isn't array", a[1])
				e.ErrorCode = "TCL WRITE ARRAY"
				return "", e
			}
			if !v.isArray {
				v.isArray, v.arr = true, map[string]string{}
			}
			v.hasDef, v.def = true, a[2]
			return "", nil
		case "exists":
			if len(a) != 2 {
				return "", wrongArgs("array default exists arrayName")
			}
			if v == nil || (!v.isArray && !v.defined) {
				return "0", nil
			}
			if !v.isArray {
				return "", notArray()
			}
			return boolStr(v.hasDef), nil
		default:
			if len(a) != 2 {
				return "", wrongArgs("array default unset arrayName")
			}
			if v != nil && (v.isArray || v.defined) {
				if !v.isArray {
					return "", notArray()
				}
				v.hasDef, v.def = false, ""
			}
			return "", nil
		}
	case "for":
		if len(a) != 3 {
			return "", wrongArgs("array for {key value} arrayName script")
		}
		vars, err := SplitList(a[0])
		if err != nil {
			return "", err
		}
		if len(vars) != 2 {
			e := errorf("must have two variable names")
			e.ErrorCode = "TCL SYNTAX array for"
			return "", e
		}
		v, _, err := in.locateArray(a[1], true)
		if err != nil {
			return "", err
		}
		s := v.newSearch(a[1])
		defer v.dropSearch(s)
		for {
			// The array may have been unset or changed during the loop.
			cur := in.lookup(strings.TrimSpace(a[1]), false)
			if cur != v || !v.isArray || !v.hasSearch(s) {
				e := errorf("array changed during iteration")
				e.ErrorCode = "TCL READ array for"
				return "", e
			}
			var key string
			found := false
			for s.next < len(s.keys) {
				k := s.keys[s.next]
				s.next++
				if _, ok := v.arr[k]; ok {
					key, found = k, true
					break
				}
			}
			if !found {
				return "", nil
			}
			if err := in.SetVar(vars[0], key); err != nil {
				return "", err
			}
			val, ok, err := in.readVar(a[1]+"("+key+")", true)
			if err != nil {
				return "", err
			}
			if !ok {
				continue
			}
			if err := in.SetVar(vars[1], val); err != nil {
				return "", err
			}
			stop, err := in.loopBody(c, 4, "array for")
			if err != nil || stop {
				return "", err
			}
		}
	}
	return "", nil
}

// locateArray finds an array variable, running its array traces. With need
// the variable must be an array.
func (in *Interp) locateArray(full string, need bool) (*variable, string, error) {
	name, idx, elem := splitVarName(full)
	v := in.lookup(name, false)
	if v != nil && v.hasTraces() && !elem && (v.isArray || !v.defined) {
		if err := in.runTraces(v, name, idx, false, "array", "can't array "+quote(full)); err != nil {
			return nil, name, err
		}
		v = in.lookup(name, false)
	}
	if elem {
		v = nil
	}
	if need && (v == nil || !v.isArray) {
		e := errorf("%q isn't an array", full)
		e.ErrorCode = "TCL LOOKUP ARRAY " + full
		return nil, name, e
	}
	return v, name, nil
}

func (v *variable) sortedKeys() []string {
	keys := make([]string, 0, len(v.arr))
	for k := range v.arr {
		keys = append(keys, k)
	}
	sortStrings(keys)
	return keys
}

func (v *variable) newSearch(arrayName string) *arraySearch {
	id := 1
	if n := len(v.searches); n > 0 {
		id = v.searches[n-1].id + 1
	}
	s := &arraySearch{id: id, name: "s-" + strconv.Itoa(id) + "-" + arrayName, keys: v.sortedKeys()}
	v.searches = append(v.searches, s)
	return s
}

func (v *variable) dropSearch(s *arraySearch) {
	for i, t := range v.searches {
		if t == s {
			v.searches = append(v.searches[:i:i], v.searches[i+1:]...)
			return
		}
	}
}

func findSearch(v *variable, arrayName, handle string) (*arraySearch, error) {
	for _, s := range v.searches {
		if s.name == handle {
			return s, nil
		}
	}
	var msg string
	rest := strings.TrimPrefix(handle, "s-")
	i := 0
	for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
		i++
	}
	switch {
	case !strings.HasPrefix(handle, "s-") || i == 0 || i >= len(rest) || rest[i] != '-':
		msg = "illegal search identifier " + quote(handle)
	case rest[i+1:] != arrayName:
		msg = "search identifier " + quote(handle) + " isn't for variable " + quote(arrayName)
	default:
		msg = "couldn't find search " + quote(handle)
	}
	e := errorf("%s", msg)
	e.ErrorCode = "TCL LOOKUP ARRAYSEARCH " + handle
	return nil, e
}

func (v *variable) hasSearch(s *arraySearch) bool {
	for _, t := range v.searches {
		if t == s {
			return true
		}
	}
	return false
}
