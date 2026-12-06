package tickle

import (
	"strconv"
	"strings"
)

func registerExtra(in *Interp) {
	in.Register("clock", cmdClock)
	in.Register("tcl::prefix", cmdPrefix)
	for _, sub := range []string{"bytelength", "cat", "compare", "equal", "first", "index", "is", "last", "length", "map",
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
