package tickle

import (
	"math"
	"math/big"
	"strconv"
	"strings"
)

func registerExtra(in *Interp) {
	in.Register("lremove", cmdLremove)
	in.Register("lseq", cmdLseq)
	in.Register("clock", cmdClock)
	in.Register("tcl::prefix", cmdPrefix)
	for _, sub := range []string{"cat", "compare", "equal", "first", "index", "insert", "is", "last", "length", "map",
		"match", "range", "repeat", "replace", "reverse", "tolower", "totitle", "toupper", "trim", "trimleft",
		"trimright", "wordend", "wordstart"} {
		sub := sub
		in.Register("tcl::string::"+sub, func(in *Interp, c *Call) (string, error) {
			args := append([]string{"string", sub}, c.Args[1:]...)
			cc := *c
			cc.Args = args
			in.stringDirect = true
			r, err := cmdString(in, &cc)
			in.stringDirect = false
			if e, ok := err.(*Exception); ok && strings.HasPrefix(e.Value, "wrong # args: should be \"string "+sub) {
				e.Value = strings.Replace(e.Value, "\"string "+sub, "\"tcl::string::"+sub, 1)
			}
			return r, err
		})
	}
}

func cmdLremove(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgs("lremove list ?index ...?")
	}
	l, err := SplitList(c.Args[1])
	if err != nil {
		return "", err
	}
	drop := map[int]bool{}
	for _, a := range c.Args[2:] {
		i, err := parseIndex(a, len(l))
		if err != nil {
			return "", err
		}
		drop[i] = true
	}
	out := make([]string, 0, len(l))
	for i, v := range l {
		if !drop[i] {
			out = append(out, v)
		}
	}
	return JoinList(out), nil
}

// cmdPrefix implements tcl::prefix match, all and longest.
func cmdPrefix(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgs("tcl::prefix subcommand ?arg ...?")
	}
	sub, err := matchWord(c.Args[1], []string{"all", "longest", "match"}, "subcommand", true)
	if err != nil {
		if ex, ok := err.(*Exception); ok {
			ex.Value = strings.Replace(ex.Value, "bad subcommand", "unknown or ambiguous subcommand", 1)
		}
		return "", err
	}
	a := c.Args[2:]
	switch sub {
	case "all", "longest":
		if len(a) != 2 {
			return "", wrongArgs("tcl::prefix " + sub + " table string")
		}
		table, err := SplitList(a[0])
		if err != nil {
			return "", err
		}
		var hits []string
		for _, t := range table {
			if strings.HasPrefix(t, a[1]) {
				hits = append(hits, t)
			}
		}
		if sub == "all" {
			return JoinList(hits), nil
		}
		if len(hits) == 0 {
			return "", nil
		}
		p := hits[0]
		for _, h := range hits[1:] {
			n := 0
			pr, hr := []rune(p), []rune(h)
			for n < len(pr) && n < len(hr) && pr[n] == hr[n] {
				n++
			}
			p = string(pr[:n])
		}
		return p, nil
	}
	if len(a) < 2 {
		return "", wrongArgs("tcl::prefix match ?options? table string")
	}
	var (
		exact      bool
		msg        = "option"
		errOpts    []string
		hasErrOpts bool
	)
	opts := a[:len(a)-2]
	for i := 0; i < len(opts); i++ {
		o, err := matchOption(opts[i], []string{"-error", "-exact", "-message"})
		if err != nil {
			return "", err
		}
		switch o {
		case "-exact":
			exact = true
		case "-message", "-error":
			if i+1 >= len(opts) {
				return "", errorf("missing value for %s", o)
			}
			i++
			if o == "-message" {
				msg = opts[i]
				break
			}
			l, err := SplitList(opts[i])
			if err != nil {
				return "", err
			}
			if len(l)%2 != 0 {
				return "", errorf("error options must have an even number of elements")
			}
			errOpts, hasErrOpts = l, true
		}
	}
	table, err := SplitList(a[len(a)-2])
	if err != nil {
		return "", err
	}
	s := a[len(a)-1]
	var hits []string
	for _, t := range table {
		if t == s {
			return t, nil
		}
		if !exact && strings.HasPrefix(t, s) {
			hits = append(hits, t)
		}
	}
	if len(hits) == 1 {
		return hits[0], nil
	}
	if len(hits) > 1 && allEqual(hits) {
		return hits[0], nil
	}
	var e *Exception
	switch {
	case len(table) == 0:
		e = errorf("bad %s %q: no valid options", msg, s)
	case len(hits) > 1:
		e = errorf("ambiguous %s %q: must be %s", msg, s, joinOr(table))
	default:
		e = errorf("bad %s %q: must be %s", msg, s, joinOr(table))
	}
	e.ErrorCode = "TCL LOOKUP INDEX " + msg + " " + s
	if hasErrOpts {
		if len(errOpts) == 0 {
			return "", nil
		}
		level, code := 0, CodeError
		for i := 0; i+1 < len(errOpts); i += 2 {
			switch errOpts[i] {
			case "-level":
				level, _ = strconv.Atoi(errOpts[i+1])
			case "-code":
				if n, err := strconv.Atoi(errOpts[i+1]); err == nil {
					code = Code(n)
				}
			}
		}
		if level > 0 {
			return "", &Exception{Code: CodeReturn, ReturnCode: code, Level: level, Value: e.Value, ErrorCode: e.ErrorCode}
		}
	}
	return "", e
}

func allEqual(l []string) bool {
	for _, s := range l[1:] {
		if s != l[0] {
			return false
		}
	}
	return true
}

// ---- lseq ----

var lseqOps = []string{"..", "to", "count", "by"}

type seqArg struct {
	text string
	n    num
	kw   string
}

// objPrecision is the number of digits after the decimal point in the text
// of a floating-point argument, as Tcl measures it for rounding.
func objPrecision(a *seqArg) int {
	if a == nil || a.n.isInt() || strings.ContainsAny(a.text, "eE") {
		return 0
	}
	if i := strings.IndexByte(a.text, '.'); i >= 0 {
		return len(a.text) - i - 1
	}
	return 0
}

func maxPrecision(args ...*seqArg) int {
	p := 0
	for _, a := range args {
		if q := objPrecision(a); q > p {
			p = q
		}
	}
	return p
}

func arithRound(d float64, n int) float64 {
	if n == 0 {
		return d
	}
	f := math.Pow(10, float64(n))
	return math.Round(d*f) / f
}

func cmdLseq(in *Interp, c *Call) (string, error) {
	usage := wrongArgs("lseq n ??op? n ??by? n??")
	args := c.Args[1:]
	if len(args) > 5 {
		return "", usage
	}
	const (
		numeric = 1
		keyword = 2
	)
	allowed := numeric
	var vals []*seqArg
	key := 0
	remNums := 3
	useDoubles := 0
	for i, a := range args {
		key *= 10
		last := i == len(args)-1
		var got *seqArg
		kind := 0
		if allowed&numeric != 0 {
			if n, ok := parseNumber(a); ok {
				got, kind = &seqArg{text: a, n: n}, numeric
			}
		}
		if kind == 0 && allowed&keyword != 0 {
			if k, err := matchWord(a, lseqOps, "range operation", false); err == nil {
				if last {
					return "", errorf("missing %q value.", a)
				}
				got, kind = &seqArg{text: a, kw: k}, keyword
			}
		}
		if kind == 0 {
			if allowed&numeric == 0 {
				_, err := matchWord(a, lseqOps, "operation", true)
				return "", err
			}
			e := errorf("expected number but got %q", a)
			e.ErrorCode = "TCL VALUE NUMBER"
			return "", e
		}
		if kind == numeric {
			if got.n.k == kBig {
				return "", errorf("integer value too large to represent")
			}
			remNums--
			key += 1
			allowed = keyword
			if remNums != 1 || len(args)-1-i != 2 {
				allowed |= numeric
			}
			if !got.n.isInt() {
				useDoubles++
			}
		} else {
			key += 2
			allowed = numeric
		}
		vals = append(vals, got)
	}
	var start, end, step, count *seqArg
	zero := &seqArg{text: "0", n: intNum(0)}
	one := &seqArg{text: "1", n: intNum(1)}
	switch key {
	case 1:
		start, count, step = zero, vals[0], one
		useDoubles = 0
	case 11:
		start, end = vals[0], vals[1]
	case 111:
		start, end, step = vals[0], vals[1], vals[2]
	case 121:
		switch vals[1].kw {
		case "..", "to":
			start, end = vals[0], vals[2]
		case "by":
			start, count, step = zero, vals[0], vals[2]
		case "count":
			start, count, step = vals[0], vals[2], one
		}
	case 1211:
		switch vals[1].kw {
		case "..", "to":
			start, end, step = vals[0], vals[2], vals[3]
		case "count":
			start, count, step = vals[0], vals[2], vals[3]
		default:
			return "", usage
		}
	case 1121:
		if vals[2].kw != "by" {
			return "", usage
		}
		start, end, step = vals[0], vals[1], vals[3]
	case 12121:
		if vals[3].kw != "by" {
			return "", usage
		}
		step = vals[4]
		switch vals[1].kw {
		case "..", "to":
			start, end = vals[0], vals[2]
		case "count":
			start, count = vals[0], vals[2]
		default:
			return "", usage
		}
	default:
		return "", usage
	}
	if count != nil && !count.n.isInt() {
		d := count.n.float()
		if useDoubles > 0 {
			useDoubles--
		}
		if !math.IsInf(d, 0) && !math.IsNaN(d) && math.Floor(d) == d && math.Abs(d) < 9e18 {
			count = &seqArg{text: strconv.FormatInt(int64(d), 10), n: intNum(int64(d))}
		}
	}
	return newArithSeries(useDoubles > 0, start, end, step, count)
}

// matchWord resolves a keyword that may be abbreviated. With wantErr it
// builds Tcl's "bad operation" message in the order the keywords are listed.
func matchWord(arg string, names []string, what string, wantErr bool) (string, error) {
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
	e := errorf("%s %s %q: must be %s", word, what, arg, joinOr(names))
	e.ErrorCode = "TCL LOOKUP INDEX " + what
	return "", e
}

func newArithSeries(useDoubles bool, start, end, step, count *seqArg) (string, error) {
	var length int64 = -1
	if count != nil {
		if !count.n.isInt() || !count.n.big().IsInt64() {
			return "", expectedInt(count.text)
		}
		length = count.n.big().Int64()
	}
	noStep := step == nil
	if noStep {
		step = &seqArg{text: "1", n: intNum(1)}
	}
	if start == nil {
		start = &seqArg{text: "0", n: intNum(0)}
	}
	dstart, dstep := start.n.float(), step.n.float()
	var istart, istep, iend int64
	toInt := func(n num) int64 {
		if n.isInt() {
			return n.big().Int64()
		}
		return int64(n.float())
	}
	istart, istep = toInt(start.n), toInt(step.n)
	var dend float64
	precision := -1
	if end != nil {
		dend, iend = end.n.float(), toInt(end.n)
		if noStep {
			if useDoubles && dstart > dend || !useDoubles && istart > iend {
				istep, dstep = -1, -1
			}
		}
		if count == nil {
			if useDoubles {
				if math.IsInf(dstart, 0) || math.IsInf(dend, 0) {
					return "", errorf("max length of a Tcl list exceeded")
				}
				if math.IsNaN(dstart) || math.IsNaN(dend) {
					bad := dstart
					if !math.IsNaN(dstart) {
						bad = dend
					}
					return "", errorf("cannot use non-numeric floating-point value \"%s\" to estimate length of arith-series", formatFloat(bad))
				}
				precision = maxPrecision(start, end, step)
				length = seqLenDbl(dstart, dend, dstep, precision)
			} else {
				length = seqLenInt(istart, iend, istep)
			}
		}
	} else if useDoubles {
		precision = maxPrecision(start, nil, step)
	}
	if length > 50_000_000 {
		e := errorf("max length of a Tcl list exceeded")
		e.ErrorCode = "TCL MEMORY"
		return "", e
	}
	if length <= 0 {
		return "", nil
	}
	out := make([]string, 0, length)
	if useDoubles {
		if math.IsNaN(dstart + float64(length-1)*dstep) {
			e := errorf("domain error: argument not in valid range")
			e.ErrorCode = "ARITH DOMAIN {domain error: argument not in valid range}"
			return "", e
		}
		if precision < 0 {
			precision = maxPrecision(start, end, step)
		}
		for i := int64(0); i < length; i++ {
			d := dstart
			if i != 0 {
				d += float64(i) * dstep
			}
			out = append(out, formatFloat(arithRound(d, precision)))
		}
	} else {
		last := new(big.Int).Mul(big.NewInt(length-1), big.NewInt(istep))
		last.Add(last, big.NewInt(istart))
		if !last.IsInt64() {
			return "", errorf("invalid arithmetic series parameter values")
		}
		for i := int64(0); i < length; i++ {
			out = append(out, strconv.FormatInt(istart+i*istep, 10))
		}
	}
	return JoinList(out), nil
}

func seqLenInt(start, end, step int64) int64 {
	if step < 0 && end-start > 0 || step > 0 && end-start < 0 {
		return 0
	}
	if step == 0 {
		return 1
	}
	n := (end-start)/step + 1
	if n < 0 {
		n = 0
	}
	return n
}

func seqLenDbl(start, end, step float64, precision int) int64 {
	if step == 0 {
		return 1
	}
	if precision > 0 {
		f := math.Pow(10, float64(precision))
		start, end, step = start*f, end*f, step*f
	}
	end -= start
	if end >= -9.2e18 && end <= 9.2e18 && step >= -9.2e18 && step <= 9.2e18 {
		round := func(x float64) int64 {
			if x < 0 {
				return int64(x - 0.5)
			}
			return int64(x + 0.5)
		}
		ie, is := round(end), round(step)
		if is != 0 {
			n := ie/is + 1
			if n < 0 {
				n = 0
			}
			return n
		}
	}
	n := end/step + 1
	if n <= 0 {
		n = 1
	}
	return int64(n)
}
