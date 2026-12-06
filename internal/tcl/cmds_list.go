package tcl

import (
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

func registerLists(in *Interp) {
	for name, fn := range map[string]CmdFunc{
		"list": cmdList, "llength": cmdLlength, "lindex": cmdLindex, "lappend": cmdLappend,
		"lrange": cmdLrange, "lsearch": cmdLsearch, "lsort": cmdLsort, "lreplace": cmdLreplace,
		"linsert": cmdLinsert, "lreverse": cmdLreverse, "lassign": cmdLassign, "join": cmdJoin,
		"split": cmdSplit, "ledit": cmdLedit, "lrepeat": cmdLrepeat, "lmap": cmdLmap, "lset": cmdLset,
	} {
		in.Register(name, fn)
	}
}

// parseIndex reads a list index: an integer, "end", "end-N", "end+N" or
// "N+M" / "N-M". It returns an index that may lie outside the list.
func parseIndex(s string, length int) (int, error) {
	bad := errorf("bad index %q: must be integer?[+-]integer? or end?[+-]integer?", s)
	if strings.HasPrefix(s, "end") {
		rest := s[3:]
		if rest == "" {
			return length - 1, nil
		}
		if rest[0] != '-' && rest[0] != '+' {
			return 0, bad
		}
		n, err := strconv.Atoi(rest[1:])
		if err != nil {
			return 0, bad
		}
		if rest[0] == '-' {
			return length - 1 - n, nil
		}
		return length - 1 + n, nil
	}
	if n, err := strconv.Atoi(s); err == nil {
		return n, nil
	}
	for i := 1; i < len(s); i++ {
		if s[i] == '+' || s[i] == '-' {
			a, err1 := strconv.Atoi(s[:i])
			b, err2 := strconv.Atoi(s[i+1:])
			if err1 != nil || err2 != nil {
				return 0, bad
			}
			if s[i] == '-' {
				b = -b
			}
			return a + b, nil
		}
	}
	return 0, bad
}

func cmdList(in *Interp, c *Call) (string, error) { return JoinList(c.Args[1:]), nil }

func cmdLlength(in *Interp, c *Call) (string, error) {
	if err := checkArgs(c, 1, 1, "llength list"); err != nil {
		return "", err
	}
	l, err := SplitList(c.Args[1])
	if err != nil {
		return "", err
	}
	return strconv.Itoa(len(l)), nil
}

func cmdLindex(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgs("lindex list ?index ...?")
	}
	cur := c.Args[1]
	idxs := c.Args[2:]
	if len(idxs) == 1 {
		// A single argument may itself be a list of indices.
		if l, err := SplitList(idxs[0]); err == nil && len(l) != 1 {
			idxs = l
		}
	}
	for _, ix := range idxs {
		l, err := SplitList(cur)
		if err != nil {
			return "", err
		}
		i, err := parseIndex(ix, len(l))
		if err != nil {
			return "", err
		}
		if i < 0 || i >= len(l) {
			return "", nil
		}
		cur = l[i]
	}
	return cur, nil
}

func cmdLappend(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgs("lappend varName ?value ...?")
	}
	var l []string
	if in.VarExists(c.Args[1]) {
		s, err := in.GetVar(c.Args[1])
		if err != nil {
			return "", err
		}
		l, err = SplitList(s)
		if err != nil {
			return "", err
		}
	}
	l = append(l, c.Args[2:]...)
	r := JoinList(l)
	if err := in.SetVar(c.Args[1], r); err != nil {
		return "", err
	}
	return r, nil
}

func cmdLrange(in *Interp, c *Call) (string, error) {
	if err := checkArgs(c, 3, 3, "lrange list first last"); err != nil {
		return "", err
	}
	l, err := SplitList(c.Args[1])
	if err != nil {
		return "", err
	}
	a, err := parseIndex(c.Args[2], len(l))
	if err != nil {
		return "", err
	}
	b, err := parseIndex(c.Args[3], len(l))
	if err != nil {
		return "", err
	}
	if a < 0 {
		a = 0
	}
	if b >= len(l) {
		b = len(l) - 1
	}
	if a > b {
		return "", nil
	}
	return JoinList(l[a : b+1]), nil
}

func cmdLreverse(in *Interp, c *Call) (string, error) {
	if err := checkArgs(c, 1, 1, "lreverse list"); err != nil {
		return "", err
	}
	l, err := SplitList(c.Args[1])
	if err != nil {
		return "", err
	}
	for i, j := 0, len(l)-1; i < j; i, j = i+1, j-1 {
		l[i], l[j] = l[j], l[i]
	}
	return JoinList(l), nil
}

func cmdLreplace(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 4 {
		return "", wrongArgs("lreplace list first last ?element ...?")
	}
	l, err := SplitList(c.Args[1])
	if err != nil {
		return "", err
	}
	a, err := parseIndex(c.Args[2], len(l))
	if err != nil {
		return "", err
	}
	b, err := parseIndex(c.Args[3], len(l))
	if err != nil {
		return "", err
	}
	if a < 0 {
		a = 0
	}
	if a > len(l) {
		a = len(l)
	}
	if b >= len(l) {
		b = len(l) - 1
	}
	if b < a-1 {
		b = a - 1
	}
	out := append([]string{}, l[:a]...)
	out = append(out, c.Args[4:]...)
	out = append(out, l[b+1:]...)
	return JoinList(out), nil
}

func cmdLinsert(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 3 {
		return "", wrongArgs("linsert list index ?element ...?")
	}
	l, err := SplitList(c.Args[1])
	if err != nil {
		return "", err
	}
	// For insertion "end" means just past the last element.
	var at int
	if c.Args[2] == "end" {
		at = len(l)
	} else {
		at, err = parseIndex(c.Args[2], len(l))
		if err != nil {
			return "", err
		}
		if strings.HasPrefix(c.Args[2], "end-") || strings.HasPrefix(c.Args[2], "end+") {
			at++
		}
	}
	if at < 0 {
		at = 0
	}
	if at > len(l) {
		at = len(l)
	}
	out := append([]string{}, l[:at]...)
	out = append(out, c.Args[3:]...)
	out = append(out, l[at:]...)
	return JoinList(out), nil
}

func cmdLassign(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgs("lassign list ?varname ...?")
	}
	l, err := SplitList(c.Args[1])
	if err != nil {
		return "", err
	}
	names := c.Args[2:]
	for i, n := range names {
		v := ""
		if i < len(l) {
			v = l[i]
		}
		if err := in.SetVar(n, v); err != nil {
			return "", err
		}
	}
	if len(l) > len(names) {
		return JoinList(l[len(names):]), nil
	}
	return "", nil
}

func cmdJoin(in *Interp, c *Call) (string, error) {
	if err := checkArgs(c, 1, 2, "join list ?joinString?"); err != nil {
		return "", err
	}
	l, err := SplitList(c.Args[1])
	if err != nil {
		return "", err
	}
	sep := " "
	if len(c.Args) == 3 {
		sep = c.Args[2]
	}
	return strings.Join(l, sep), nil
}

func cmdSplit(in *Interp, c *Call) (string, error) {
	if err := checkArgs(c, 1, 2, "split string ?splitChars?"); err != nil {
		return "", err
	}
	s := c.Args[1]
	chars := " \t\n\r"
	if len(c.Args) == 3 {
		chars = c.Args[2]
	}
	var out []string
	if chars == "" {
		for _, r := range s {
			out = append(out, string(r))
		}
		return JoinList(out), nil
	}
	cur := 0
	for i := 0; i < len(s); {
		r, w := utf8.DecodeRuneInString(s[i:])
		if strings.ContainsRune(chars, r) {
			out = append(out, s[cur:i])
			cur = i + w
		}
		i += w
	}
	out = append(out, s[cur:])
	if s == "" {
		return "", nil
	}
	return JoinList(out), nil
}

func cmdLrepeat(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgs("lrepeat count ?element ...?")
	}
	n, err := strconv.Atoi(c.Args[1])
	if err != nil || n < 0 {
		return "", errorf("bad count %q: must be integer >= 0", c.Args[1])
	}
	if n*(len(c.Args)-2) > 1<<22 {
		return "", errorf("max length of a Tcl list (%d elements) exceeded", 1<<22)
	}
	var out []string
	for i := 0; i < n; i++ {
		out = append(out, c.Args[2:]...)
	}
	return JoinList(out), nil
}

func cmdLmap(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 4 || len(c.Args)%2 != 0 {
		return "", wrongArgs("lmap varList list ?varList list ...? command")
	}
	type group struct{ vars, items []string }
	var groups []group
	maxIter := 0
	for i := 1; i < len(c.Args)-1; i += 2 {
		vars, err := SplitList(c.Args[i])
		if err != nil || len(vars) == 0 {
			return "", errorf("lmap varlist is empty")
		}
		items, err := SplitList(c.Args[i+1])
		if err != nil {
			return "", err
		}
		groups = append(groups, group{vars, items})
		if n := (len(items) + len(vars) - 1) / len(vars); n > maxIter {
			maxIter = n
		}
	}
	var out []string
	for it := 0; it < maxIter; it++ {
		for _, g := range groups {
			for k, v := range g.vars {
				val := ""
				if idx := it*len(g.vars) + k; idx < len(g.items) {
					val = g.items[idx]
				}
				if err := in.SetVar(v, val); err != nil {
					return "", c.context(err, "setting lmap loop variable %q", v)
				}
			}
		}
		if err := in.tick(); err != nil {
			return "", err
		}
		r, err := in.evalBody(c, len(c.Args)-1)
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
		out = append(out, r)
	}
	return JoinList(out), nil
}

func cmdLset(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 3 {
		return "", wrongArgs("lset listVar ?index? value")
	}
	cur, err := in.GetVar(c.Args[1])
	if err != nil {
		return "", err
	}
	val := c.Args[len(c.Args)-1]
	idxs := c.Args[2 : len(c.Args)-1]
	if len(idxs) == 1 {
		if l, err := SplitList(idxs[0]); err == nil && len(l) != 1 {
			idxs = l
		}
	}
	r, err := lsetRec(cur, idxs, val)
	if err != nil {
		return "", err
	}
	if err := in.SetVar(c.Args[1], r); err != nil {
		return "", err
	}
	return r, nil
}

func lsetRec(list string, idxs []string, val string) (string, error) {
	if len(idxs) == 0 {
		return val, nil
	}
	l, err := SplitList(list)
	if err != nil {
		return "", err
	}
	i, err := parseIndex(idxs[0], len(l))
	if err != nil {
		return "", err
	}
	if i < 0 || i > len(l) {
		return "", errorf("list index out of range")
	}
	if i == len(l) {
		l = append(l, "")
	}
	sub, err := lsetRec(l[i], idxs[1:], val)
	if err != nil {
		return "", err
	}
	l[i] = sub
	return JoinList(l), nil
}

func cmdLsearch(in *Interp, c *Call) (string, error) {
	args := c.Args[1:]
	mode := "glob"
	all, inline, not, nocase := false, false, false, false
	var start = 0
	for len(args) > 2 && strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "-exact", "-glob", "-regexp", "-integer", "-real", "-ascii":
			mode = args[0][1:]
		case "-all":
			all = true
		case "-inline":
			inline = true
		case "-not":
			not = true
		case "-nocase":
			nocase = true
		case "-start":
			if len(args) < 4 {
				return "", errorf("missing starting index")
			}
			n, err := strconv.Atoi(args[1])
			if err != nil {
				return "", err
			}
			start = n
			args = args[1:]
		default:
			return "", errorf("bad option %q", args[0])
		}
		args = args[1:]
	}
	if len(args) != 2 {
		return "", wrongArgs("lsearch ?-option value ...? list pattern")
	}
	l, err := SplitList(args[0])
	if err != nil {
		return "", err
	}
	pat := args[1]
	var hits []int
	for i := start; i < len(l); i++ {
		if i < 0 {
			continue
		}
		var m bool
		switch mode {
		case "exact", "ascii":
			if nocase {
				m = strings.EqualFold(l[i], pat)
			} else {
				m = l[i] == pat
			}
		case "glob":
			m = globMatch(pat, l[i], nocase)
		case "integer", "real":
			a, ok1 := parseNumber(l[i])
			b, ok2 := parseNumber(pat)
			m = ok1 && ok2 && a.float() == b.float()
		case "regexp":
			re, err := compileRegexp(pat, nocase)
			if err != nil {
				return "", err
			}
			m = re.MatchString(l[i])
		}
		if m != not {
			hits = append(hits, i)
			if !all {
				break
			}
		}
	}
	if inline {
		var out []string
		for _, h := range hits {
			out = append(out, l[h])
		}
		if all {
			return JoinList(out), nil
		}
		if len(out) == 0 {
			return "", nil
		}
		return out[0], nil
	}
	if all {
		var out []string
		for _, h := range hits {
			out = append(out, strconv.Itoa(h))
		}
		return JoinList(out), nil
	}
	if len(hits) == 0 {
		return "-1", nil
	}
	return strconv.Itoa(hits[0]), nil
}

func cmdLsort(in *Interp, c *Call) (string, error) {
	args := c.Args[1:]
	mode, decreasing, unique, nocase := "ascii", false, false, false
	index := ""
	for len(args) > 1 && strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "-ascii", "-integer", "-real", "-dictionary":
			mode = args[0][1:]
		case "-increasing":
			decreasing = false
		case "-decreasing":
			decreasing = true
		case "-unique":
			unique = true
		case "-nocase":
			nocase = true
		case "-index":
			if len(args) < 3 {
				return "", errorf("\"-index\" option must be followed by list index")
			}
			index = args[1]
			args = args[1:]
		default:
			return "", errorf("bad option %q", args[0])
		}
		args = args[1:]
	}
	if len(args) != 1 {
		return "", wrongArgs("lsort ?-option value ...? list")
	}
	l, err := SplitList(args[0])
	if err != nil {
		return "", err
	}
	key := func(s string) string {
		if index == "" {
			return s
		}
		sub, err := SplitList(s)
		if err != nil {
			return s
		}
		i, err := parseIndex(index, len(sub))
		if err != nil || i < 0 || i >= len(sub) {
			return ""
		}
		return sub[i]
	}
	var sortErr error
	less := func(a, b string) int {
		a, b = key(a), key(b)
		switch mode {
		case "integer", "real":
			x, ok1 := parseNumber(a)
			y, ok2 := parseNumber(b)
			if !ok1 || !ok2 {
				if sortErr == nil {
					bad := a
					if ok1 {
						bad = b
					}
					sortErr = errorf("expected %s but got %q", map[string]string{"integer": "integer", "real": "floating-point number"}[mode], bad)
				}
				return 0
			}
			fx, fy := x.float(), y.float()
			switch {
			case fx < fy:
				return -1
			case fx > fy:
				return 1
			}
			return 0
		case "dictionary":
			return dictCompare(a, b)
		}
		if nocase {
			a, b = strings.ToLower(a), strings.ToLower(b)
		}
		return strings.Compare(a, b)
	}
	sort.SliceStable(l, func(i, j int) bool {
		c := less(l[i], l[j])
		if decreasing {
			return c > 0
		}
		return c < 0
	})
	if sortErr != nil {
		return "", sortErr
	}
	if unique {
		out := l[:0]
		for i, e := range l {
			if i == 0 || less(out[len(out)-1], e) != 0 {
				out = append(out, e)
			}
		}
		l = out
	}
	return JoinList(l), nil
}

// dictCompare orders strings the way "lsort -dictionary" does: case
// insensitively, with runs of digits compared as numbers.
func dictCompare(a, b string) int {
	la, lb := strings.ToLower(a), strings.ToLower(b)
	i, j := 0, 0
	for i < len(la) && j < len(lb) {
		if la[i] >= '0' && la[i] <= '9' && lb[j] >= '0' && lb[j] <= '9' {
			si := i
			for i < len(la) && la[i] >= '0' && la[i] <= '9' {
				i++
			}
			sj := j
			for j < len(lb) && lb[j] >= '0' && lb[j] <= '9' {
				j++
			}
			na := strings.TrimLeft(la[si:i], "0")
			nb := strings.TrimLeft(lb[sj:j], "0")
			if len(na) != len(nb) {
				if len(na) < len(nb) {
					return -1
				}
				return 1
			}
			if c := strings.Compare(na, nb); c != 0 {
				return c
			}
			continue
		}
		if la[i] != lb[j] {
			if la[i] < lb[j] {
				return -1
			}
			return 1
		}
		i++
		j++
	}
	switch {
	case i < len(la):
		return 1
	case j < len(lb):
		return -1
	}
	return strings.Compare(a, b)
}

// cmdLedit is lreplace applied to a variable.
func cmdLedit(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 4 {
		return "", wrongArgs("ledit listVar first last ?element ...?")
	}
	cur, err := in.GetVar(c.Args[1])
	if err != nil {
		return "", err
	}
	args := append([]string{"lreplace", cur}, c.Args[2:]...)
	r, err := cmdLreplace(in, &Call{Args: args})
	if err != nil {
		return "", err
	}
	return r, in.SetVar(c.Args[1], r)
}
