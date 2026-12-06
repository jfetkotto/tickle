package tickle

import (
	"math/big"
	"strconv"
	"strings"
	"unicode/utf8"
)

func registerLists(in *Interp) {
	for name, fn := range map[string]CmdFunc{
		"list": cmdList, "llength": cmdLlength, "lindex": cmdLindex, "lappend": cmdLappend,
		"lrange": cmdLrange, "lsearch": cmdLsearch, "lsort": cmdLsort, "lreplace": cmdLreplace,
		"linsert": cmdLinsert, "lreverse": cmdLreverse, "lassign": cmdLassign, "join": cmdJoin,
		"split": cmdSplit, "ledit": cmdLedit, "lrepeat": cmdLrepeat, "lmap": cmdLmap, "lfilter": cmdLfilter, "divmod": cmdDivmod, "frexp": cmdFrexp, "modf": cmdModf, "remquo": cmdRemquo, "lset": cmdLset,
	} {
		in.Register(name, fn)
	}
}

// parseIndex reads a list index: an integer, "end", "end-N", "end+N" or
// "N+M" / "N-M". It returns an index that may lie outside the list.
func parseIndex(s string, length int) (int, error) {
	bad := errorf("bad index %q: must be integer?[+-]integer? or end?[+-]integer?", s)
	bad.ErrorCode = "TCL VALUE INDEX"
	const far = 1 << 60
	clamp := func(v *big.Int) int {
		if v.Cmp(big.NewInt(far)) > 0 {
			return far
		}
		if v.Cmp(big.NewInt(-far)) < 0 {
			return -far
		}
		return int(v.Int64())
	}
	// operand reads an integer with no leading sign or space.
	operand := func(t string) (*big.Int, bool) {
		if t == "" || isTclSpace(t[0]) {
			return nil, false
		}
		n, ok := parseNumber(t)
		if !ok || !n.isInt() || isTclSpace(t[len(t)-1]) {
			return nil, false
		}
		return n.big(), true
	}
	if strings.HasPrefix(s, "end") {
		rest := s[3:]
		if rest == "" {
			return length - 1, nil
		}
		if rest[0] != '-' && rest[0] != '+' {
			return 0, bad
		}
		n, ok := operand(rest[1:])
		if !ok {
			return 0, bad
		}
		v := new(big.Int).Set(n)
		if rest[0] == '-' {
			v.Neg(v)
		}
		return clamp(v.Add(v, big.NewInt(int64(length-1)))), nil
	}
	if n, ok := parseNumber(s); ok && n.isInt() {
		return clamp(n.big()), nil
	}
	for i := 1; i < len(s); i++ {
		if s[i] != '+' && s[i] != '-' {
			continue
		}
		left, ok := parseNumber(s[:i])
		if !ok || !left.isInt() {
			continue
		}
		right, ok := operand(s[i+1:])
		if !ok {
			continue
		}
		v := new(big.Int).Set(left.big())
		if s[i] == '-' {
			v.Sub(v, right)
		} else {
			v.Add(v, right)
		}
		return clamp(v), nil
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
	for k, ix := range idxs {
		l, err := SplitList(cur)
		if err != nil {
			return "", err
		}
		i, err := parseIndex(ix, len(l))
		if err != nil {
			return "", err
		}
		if i < 0 || i >= len(l) {
			for _, rest := range idxs[k+1:] {
				if _, err := parseIndex(rest, 0); err != nil {
					return "", err
				}
			}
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
	_, exists, _ := in.readVar(c.Args[1], false)
	{
		s, _, err := in.readForUpdate(c.Args[1], true)
		if err != nil && exists {
			return "", err
		}
		if exists {
			l, err = SplitList(s)
			if err != nil {
				return "", err
			}
			if len(c.Args) == 2 {
				return s, nil
			}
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
		return "", wrongArgs("lassign list ?varName ...?")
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
		return "", wrongArgs("lrepeat count ?value ...?")
	}
	n64, err := wideArg(c.Args[1])
	if err != nil {
		return "", err
	}
	n := int(n64)
	if n64 < 0 || n64 > 1<<40 {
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

func cmdLmap(in *Interp, c *Call) (string, error) { return lmapImpl(in, c, false) }

func cmdLfilter(in *Interp, c *Call) (string, error) { return lmapImpl(in, c, true) }

func lmapImpl(in *Interp, c *Call, filter bool) (string, error) {
	cmdName := "lmap"
	if filter {
		cmdName = "lfilter"
	}
	if len(c.Args) < 4 || len(c.Args)%2 != 0 {
		return "", wrongArgs(cmdName + " varList list ?varList list ...? command")
	}
	type group struct{ vars, items []string }
	var groups []group
	maxIter := 0
	for i := 1; i < len(c.Args)-1; i += 2 {
		vars, err := SplitList(c.Args[i])
		if err != nil {
			return "", err
		}
		if len(vars) == 0 {
			return "", errorf("%s varlist is empty", cmdName)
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
		var cur []string
		for _, g := range groups {
			for k, v := range g.vars {
				val := ""
				if idx := it*len(g.vars) + k; idx < len(g.items) {
					val = g.items[idx]
				}
				cur = append(cur, val)
				if err := in.SetVar(v, val); err != nil {
					if in.execLambda != "" {
						return "", c.context(err, "setting "+cmdName+" loop variable %q", v)
					}
					return "", addContext(err, "setting "+cmdName+" loop variable %q", v)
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
		if filter {
			keep, ok := parseBool(r)
			if !ok {
				return "", errorf("expected boolean value but got %q", r)
			}
			if keep {
				out = append(out, cur...)
			}
			continue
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
		if n, ok := parseNumber(idxs[0]); ok && (n.k == kBig || (n.k == kInt && n.i > 1<<31)) {
			return "", errorf("index %q out of range", idxs[0])
		}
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

// dictCompare orders strings the way "lsort -dictionary" does: case
// insensitively, with runs of digits compared as numbers.
func dictCompare(a, b string) int {
	la, lb := strings.ToLower(a), strings.ToLower(b)
	i, j := 0, 0
	zeros := 0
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
			if zeros == 0 {
				za, zb := len(la[si:i])-len(na), len(lb[sj:j])-len(nb)
				if za < zb {
					zeros = -1
				} else if za > zb {
					zeros = 1
				}
			}
			continue
		}
		if la[i] == lb[j] && a[i] != b[j] && zeros == 0 && len(la) == len(a) && len(lb) == len(b) {
			zeros = strings.Compare(a[i:i+1], b[j:j+1])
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
	if zeros != 0 {
		return zeros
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
