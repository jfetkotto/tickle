package tickle

import (
	"math/big"
	"strconv"
	"strings"
)

// matchOption resolves an option name that may be abbreviated, as Tcl does.
func matchOption(arg string, names []string) (string, error) {
	var hits []string
	for _, n := range names {
		if n == arg {
			return n, nil
		}
		if arg != "" && strings.HasPrefix(n, arg) {
			hits = append(hits, n)
		}
	}
	if len(hits) == 1 {
		return hits[0], nil
	}
	word := "bad"
	if len(hits) > 1 {
		word = "ambiguous"
	}
	e := errorf("%s option %q: must be %s", word, arg, joinOr(names))
	e.ErrorCode = "TCL LOOKUP INDEX option"
	return "", e
}

// listIndex is an encoded list index: an integer, or end plus an offset.
type listIndex struct {
	fromEnd bool
	off     int
}

// decode resolves the index against the value of "end". A result below
// zero is -1.
func (x listIndex) decode(end int) int {
	r := x.off
	if x.fromEnd {
		r = end + x.off
	}
	if r < 0 {
		return -1
	}
	return r
}

// encodeIndex parses one element of an -index value, rejecting indices that
// can never lie inside a list.
func encodeIndex(s string) (listIndex, error) {
	n, err := parseIndex(s, 0)
	if err != nil {
		return listIndex{}, err
	}
	out := func() error {
		e := errorf("index %q cannot select an element from any list", s)
		e.ErrorCode = "TCL VALUE INDEX OUTOFRANGE"
		return e
	}
	if strings.HasPrefix(s, "end") {
		off := n + 1
		if off > 0 {
			return listIndex{}, out()
		}
		return listIndex{fromEnd: true, off: off}, nil
	}
	if n < 0 {
		return listIndex{}, out()
	}
	return listIndex{off: n}, nil
}

type indexPath []listIndex

func parseIndexPath(arg string) (indexPath, error) {
	items, err := SplitList(arg)
	if err != nil {
		return nil, err
	}
	var p indexPath
	for j, it := range items {
		x, err := encodeIndex(it)
		if err != nil {
			return nil, addContext(err, "-index option item number %d", j)
		}
		p = append(p, x)
	}
	return p, nil
}

// follow selects the element that the path points at inside v.
func (p indexPath) follow(v string) (string, error) {
	for _, x := range p {
		l, err := SplitList(v)
		if err != nil {
			return "", err
		}
		i := x.decode(len(l) - 1)
		if i < 0 || i >= len(l) {
			var e *Exception
			if i < 0 {
				raw := x.off
				if x.fromEnd {
					raw += len(l) - 1
				}
				e = errorf("element %d missing from sublist %q", raw, v)
			} else {
				e = errorf("element %d missing from sublist %q", i, v)
			}
			e.ErrorCode = "TCL OPERATION LSORT INDEXFAILED"
			return "", e
		}
		v = l[i]
	}
	return v, nil
}

func wideArg(s string) (int64, error) {
	n, ok := parseNumber(s)
	if !ok || !n.isInt() {
		return 0, expectedInt(s)
	}
	if !n.big().IsInt64() {
		return 0, errorf("integer value too large to represent")
	}
	return n.big().Int64(), nil
}

// ---- lsearch ----

var lsearchOpts = []string{"-all", "-ascii", "-bisect", "-decreasing", "-dictionary", "-exact", "-glob",
	"-increasing", "-index", "-inline", "-integer", "-nocase", "-not", "-real", "-regexp", "-sorted",
	"-start", "-subindices"}

func cmdLsearch(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 3 {
		return "", wrongArgs("lsearch ?-option value ...? list pattern")
	}
	var (
		mode                     = "glob"
		dataType                 = "ascii"
		all, inline, not, nocase bool
		bisect, increasing       = false, true
		subindices               bool
		path                     indexPath
		startArg                 string
		hasStart                 bool
		stride                   int64 = 1
	)
	end := len(c.Args) - 2
	for i := 1; i < end; i++ {
		opt, err := matchOption(c.Args[i], lsearchOpts)
		if err != nil {
			return "", err
		}
		missing := func(msg string) error {
			e := errorf("%s", msg)
			e.ErrorCode = "TCL ARGUMENT MISSING"
			return e
		}
		switch opt {
		case "-all":
			all = true
		case "-ascii", "-dictionary", "-integer", "-real":
			dataType = opt[1:]
		case "-bisect":
			mode, bisect = "sorted", true
		case "-sorted":
			mode = "sorted"
		case "-decreasing":
			increasing = false
		case "-increasing":
			increasing = true
		case "-exact", "-glob", "-regexp":
			mode = opt[1:]
		case "-inline":
			inline = true
		case "-nocase":
			nocase = true
		case "-not":
			not = true
		case "-subindices":
			subindices = true
		case "-index":
			if i > len(c.Args)-4 {
				return "", missing(`"-index" option must be followed by list index`)
			}
			i++
			p, err := parseIndexPath(c.Args[i])
			if err != nil {
				return "", err
			}
			path = p
		case "-start":
			if i > len(c.Args)-4 {
				return "", missing("missing starting index")
			}
			i++
			startArg, hasStart = c.Args[i], true
		case "-stride":
			if i > len(c.Args)-4 {
				return "", missing(`"-stride" option must be followed by stride length`)
			}
			w, err := wideArg(c.Args[i+1])
			if err != nil {
				return "", err
			}
			if w < 1 {
				e := errorf("stride length must be at least 1")
				e.ErrorCode = "TCL OPERATION LSEARCH BADSTRIDE"
				return "", e
			}
			stride = w
			i++
		}
	}
	mix := func(msg string) error {
		e := errorf("%s", msg)
		e.ErrorCode = "TCL OPERATION LSEARCH BAD_OPTION_MIX"
		return e
	}
	if subindices && len(path) == 0 {
		return "", mix("-subindices cannot be used without -index option")
	}
	if bisect && (all || not) {
		return "", mix("-bisect is not compatible with -all or -not")
	}
	pat := c.Args[len(c.Args)-1]
	var re interface{ MatchString(string) bool }
	if mode == "regexp" {
		r, err := compileRegexp(pat, nocase)
		if err != nil {
			return "", err
		}
		re = r
	}
	list, err := SplitList(c.Args[len(c.Args)-2])
	if err != nil {
		return "", err
	}
	listc := len(list)
	group := int(stride)
	groupOffset := 0
	if group > 1 {
		if listc%group != 0 {
			e := errorf("list size must be a multiple of the stride length")
			e.ErrorCode = "TCL OPERATION LSEARCH BADSTRIDE"
			return "", e
		}
		if len(path) > 0 {
			groupOffset = path[0].decode(group - 1)
			if groupOffset < 0 || groupOffset >= group {
				e := errorf(`when used with "-stride", the leading "-index" value must be within the group`)
				e.ErrorCode = "TCL OPERATION LSEARCH BADINDEX"
				return "", e
			}
			path = path[1:]
		}
	}
	start := 0
	if hasStart {
		n, err := parseIndex(startArg, listc)
		if err != nil {
			return "", err
		}
		if n < 0 {
			n = 0
		}
		start = n
	}
	var patWide *big.Int
	var patFloat float64
	if mode == "exact" || mode == "sorted" {
		switch dataType {
		case "integer":
			n, ok := parseNumber(pat)
			if !ok || !n.isInt() {
				return "", expectedInt(pat)
			}
			patWide = n.big()
		case "real":
			n, ok := parseNumber(pat)
			if !ok {
				return "", expectedFloat(pat)
			}
			patFloat = n.float()
		}
	}
	if hasStart {
		if start >= listc {
			if all || inline {
				return "", nil
			}
			return "-1", nil
		}
		if group > 1 {
			start -= start % group
		}
	}
	item := func(i int) (string, error) { return path.follow(list[i+groupOffset]) }
	index := -1
	lastI := 0
	if mode == "sorted" && !all && !not {
		lower, upper := start-group, listc
		for lower+group != upper {
			i := (lower + upper) / 2
			i -= i % group
			lastI = i
			v, err := item(i)
			if err != nil {
				return "", err
			}
			var m int
			switch dataType {
			case "ascii":
				if nocase {
					m = strings.Compare(strings.ToLower(pat), strings.ToLower(v))
				} else {
					m = strings.Compare(pat, v)
				}
			case "dictionary":
				m = dictCompare(pat, v)
			case "integer":
				n, ok := parseNumber(v)
				if !ok || !n.isInt() {
					return "", expectedInt(v)
				}
				m = patWide.Cmp(n.big())
			case "real":
				n, ok := parseNumber(v)
				if !ok {
					return "", expectedFloat(v)
				}
				switch f := n.float(); {
				case patFloat == f:
					m = 0
				case patFloat < f:
					m = -1
				default:
					m = 1
				}
			}
			switch {
			case m == 0:
				index = i
				if bisect {
					lower = i
				} else {
					upper = i
				}
			case m > 0:
				if increasing {
					lower = i
				} else {
					upper = i
				}
			default:
				if increasing {
					upper = i
				} else {
					lower = i
				}
			}
		}
		if bisect && index < 0 {
			index = lower
		}
	} else {
		var out []string
		for i := start; i < listc; i += group {
			lastI = i
			v, err := item(i)
			if err != nil {
				return "", err
			}
			var m bool
			switch mode {
			case "sorted", "exact":
				switch dataType {
				case "ascii":
					if nocase {
						m = strings.ToLower(v) == strings.ToLower(pat)
					} else {
						m = v == pat
					}
				case "dictionary":
					m = dictCompare(v, pat) == 0
				case "integer":
					n, ok := parseNumber(v)
					if !ok || !n.isInt() {
						return "", expectedInt(v)
					}
					m = n.big().Cmp(patWide) == 0
				case "real":
					n, ok := parseNumber(v)
					if !ok {
						return "", expectedFloat(v)
					}
					m = n.float() == patFloat
				}
			case "glob":
				m = globMatch(pat, v, nocase)
			case "regexp":
				m = re.MatchString(v)
			}
			if not {
				m = !m
			}
			if !m {
				continue
			}
			if !all {
				index = i
				break
			}
			switch {
			case inline && subindices && len(path) > 0:
				out = append(out, v)
			case inline && subindices && group > 1:
				out = append(out, list[i+groupOffset])
			case inline && group > 1:
				out = append(out, list[i:i+group]...)
			case inline:
				out = append(out, list[i])
			case subindices:
				out = append(out, subindexResult(i+groupOffset, path, listc))
			default:
				out = append(out, strconv.Itoa(i))
			}
		}
		if all {
			return JoinList(out), nil
		}
	}
	if !inline {
		if subindices {
			return subindexResult(index+groupOffset, path, listc), nil
		}
		return strconv.Itoa(index), nil
	}
	if index < 0 {
		return "", nil
	}
	switch {
	case subindices:
		if lastI+groupOffset >= listc {
			return "", nil
		}
		return item(lastI)
	case group > 1:
		return JoinList(list[index : index+group]), nil
	}
	return list[index], nil
}

func subindexResult(first int, path indexPath, listc int) string {
	parts := []string{strconv.Itoa(first)}
	for _, x := range path {
		parts = append(parts, strconv.Itoa(x.decode(listc)))
	}
	return JoinList(parts)
}

// ---- lsort ----

var lsortOpts = []string{"-ascii", "-command", "-decreasing", "-dictionary", "-increasing", "-index",
	"-indices", "-integer", "-nocase", "-real", "-stride", "-unique"}

type sortElem struct {
	key  string
	wide *big.Int
	f    float64
	idx  int
	next *sortElem
}

func cmdLsort(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgs("lsort ?-option value ...? list")
	}
	var (
		mode           = "ascii"
		increasing     = true
		unique, nocase bool
		indices        bool
		path           indexPath
		command        []string
		group          bool
		stride         int64 = 1
	)
	end := len(c.Args) - 1
	missing := func(msg string) error {
		e := errorf("%s", msg)
		e.ErrorCode = "TCL ARGUMENT MISSING"
		return e
	}
	for i := 1; i < end; i++ {
		opt, err := matchOption(c.Args[i], lsortOpts)
		if err != nil {
			return "", err
		}
		switch opt {
		case "-ascii", "-dictionary", "-integer", "-real":
			mode = opt[1:]
		case "-command":
			if i == end-1 {
				return "", missing(`"-command" option must be followed by comparison command`)
			}
			mode = "command"
			cmd, err := SplitList(c.Args[i+1])
			if err != nil {
				return "", err
			}
			command = cmd
			i++
		case "-decreasing":
			increasing = false
		case "-increasing":
			increasing = true
		case "-index":
			if i == end-1 {
				return "", missing(`"-index" option must be followed by list index`)
			}
			p, err := parseIndexPath(c.Args[i+1])
			if err != nil {
				return "", err
			}
			path = p
			i++
		case "-nocase":
			nocase = true
		case "-unique":
			unique = true
		case "-indices":
			indices = true
		case "-stride":
			if i == end-1 {
				return "", missing(`"-stride" option must be followed by stride length`)
			}
			w, err := wideArg(c.Args[i+1])
			if err != nil {
				return "", err
			}
			if w < 2 {
				e := errorf("stride length must be at least 2")
				e.ErrorCode = "TCL OPERATION LSORT BADSTRIDE"
				return "", e
			}
			stride, group = w, true
			i++
		}
	}
	if nocase && mode == "ascii" {
		mode = "ascii-nc"
	}
	list, err := SplitList(c.Args[end])
	if err != nil {
		return "", err
	}
	if len(list) == 0 {
		return "", nil
	}
	gs := int(stride)
	groupOffset := 0
	n := len(list)
	if group {
		if n%gs != 0 {
			e := errorf("list size must be a multiple of the stride length")
			e.ErrorCode = "TCL OPERATION LSORT BADSTRIDE"
			return "", e
		}
		n /= gs
		if len(path) > 0 {
			groupOffset = path[0].decode(gs - 1)
			if groupOffset < 0 || groupOffset >= gs {
				e := errorf(`when used with "-stride", the leading "-index" value must be within the group`)
				e.ErrorCode = "TCL OPERATION LSORT BADINDEX"
				return "", e
			}
			path = path[1:]
		}
	}
	elems := make([]sortElem, n)
	for i := 0; i < n; i++ {
		idx := gs*i + groupOffset
		key, err := path.follow(list[idx])
		if err != nil {
			return "", err
		}
		e := &elems[i]
		e.key, e.idx = key, idx
		switch mode {
		case "integer":
			v, ok := parseNumber(key)
			if !ok || !v.isInt() {
				return "", expectedInt(key)
			}
			e.wide = v.big()
		case "real":
			v, ok := parseNumber(key)
			if !ok {
				return "", expectedFloat(key)
			}
			e.f = v.float()
		}
	}
	var sortErr error
	numElements := n
	cmp := func(a, b *sortElem) int {
		var order int
		switch mode {
		case "ascii":
			order = strings.Compare(a.key, b.key)
		case "ascii-nc":
			order = strings.Compare(strings.ToLower(a.key), strings.ToLower(b.key))
		case "dictionary":
			order = dictCompare(a.key, b.key)
		case "integer":
			order = a.wide.Cmp(b.wide)
		case "real":
			switch {
			case a.f < b.f:
				order = -1
			case a.f > b.f:
				order = 1
			}
		default:
			if sortErr != nil {
				return 0
			}
			args := append(append([]string(nil), command...), a.key, b.key)
			r, err := in.nonNRE(func() (string, error) { return in.Call(args...) })
			if err != nil {
				sortErr = addContext(err, "-compare command")
				return 0
			}
			v, ok := parseNumber(r)
			if !ok || !v.isInt() || !v.big().IsInt64() || v.big().Int64() != int64(int32(v.big().Int64())) {
				e := errorf("-compare command returned non-integer result")
				e.ErrorCode = "TCL OPERATION LSORT COMPARISONFAILED"
				sortErr = e
				return 0
			}
			order = v.big().Sign()
		}
		if !increasing {
			order = -order
		}
		return order
	}
	merge := func(l, r *sortElem) *sortElem {
		if l == nil {
			return r
		}
		if r == nil {
			return l
		}
		var head, tail *sortElem
		o := cmp(l, r)
		if o > 0 || (o == 0 && unique) {
			if o == 0 {
				numElements--
				l = l.next
			}
			tail, r = r, r.next
		} else {
			tail, l = l, l.next
		}
		head = tail
		for l != nil && r != nil {
			o = cmp(l, r)
			if !unique {
				if o > 0 {
					tail.next, tail, r = r, r, r.next
				} else {
					tail.next, tail, l = l, l, l.next
				}
				continue
			}
			if o >= 0 {
				if o == 0 {
					numElements--
					l = l.next
				}
				tail.next, tail, r = r, r, r.next
			} else {
				tail.next, tail, l = l, l, l.next
			}
		}
		if l != nil {
			tail.next = l
		} else {
			tail.next = r
		}
		return head
	}
	var sub [31]*sortElem
	for i := range elems {
		p := &elems[i]
		j := 0
		for ; sub[j] != nil; j++ {
			p = merge(sub[j], p)
			sub[j] = nil
		}
		if j >= 30 {
			j = 29
		}
		sub[j] = p
	}
	p := sub[0]
	for j := 1; j < 30; j++ {
		p = merge(sub[j], p)
	}
	if sortErr != nil {
		return "", sortErr
	}
	res := make([]string, 0, numElements*gs)
	for ; p != nil; p = p.next {
		switch {
		case group:
			for j := 0; j < gs; j++ {
				k := p.idx + j - groupOffset
				if indices {
					res = append(res, strconv.Itoa(k))
				} else {
					res = append(res, list[k])
				}
			}
		case indices:
			res = append(res, strconv.Itoa(p.idx))
		default:
			res = append(res, list[p.idx])
		}
	}
	return JoinList(res), nil
}
