package tickle

import (
	"os"
	"strconv"
	"strings"
	"time"
)

func fmtMicros(d time.Duration, n int64) string {
	v := float64(d.Nanoseconds()) / 1000 / float64(n)
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func cmdTime(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 || len(c.Args) > 3 {
		return "", wrongArgs("time command ?count?")
	}
	count := int64(1)
	if len(c.Args) == 3 {
		n, err := wideArg(c.Args[2])
		if err != nil {
			return "", err
		}
		count = n
	}
	if count <= 0 {
		return "0 microseconds per iteration", nil
	}
	start := time.Now()
	for i := int64(0); i < count; i++ {
		if _, err := in.evalBody(c, 1); err != nil {
			return "", err
		}
	}
	return fmtMicros(time.Since(start), count) + " microseconds per iteration", nil
}

func cmdTimerate(in *Interp, c *Call) (string, error) {
	a := c.Args[1:]
	for len(a) > 0 && strings.HasPrefix(a[0], "-") {
		switch a[0] {
		case "-direct", "-calibrate":
			a = a[1:]
		case "-overhead":
			if len(a) < 2 {
				return "", wrongArgs("timerate ?-direct? ?-calibrate? ?-overhead double? command ?time ?max-count??")
			}
			a = a[2:]
		default:
			return "", wrongArgs("timerate ?-direct? ?-calibrate? ?-overhead double? command ?time ?max-count??")
		}
	}
	if len(a) < 1 || len(a) > 3 {
		return "", wrongArgs("timerate ?-direct? ?-calibrate? ?-overhead double? command ?time ?max-count??")
	}
	budget := 1000.0
	if len(a) >= 2 {
		f, ok := parseNumber(a[1])
		if !ok {
			return "", expectedFloat(a[1])
		}
		budget = f.float()
	}
	maxCount := int64(-1)
	if len(a) == 3 {
		n, err := wideArg(a[2])
		if err != nil {
			return "", err
		}
		maxCount = n
	}
	start := time.Now()
	var n int64
	for {
		if _, err := in.Eval(a[0]); err != nil {
			return "", err
		}
		n++
		el := time.Since(start)
		if float64(el.Milliseconds()) >= budget || (maxCount >= 0 && n >= maxCount) {
			break
		}
	}
	el := time.Since(start)
	us := float64(el.Nanoseconds()) / 1000 / float64(n)
	rate := float64(n) / el.Seconds()
	return strconv.FormatFloat(us, 'f', 6, 64) + " µs/# " + strconv.FormatInt(n, 10) + " # " +
		strconv.FormatFloat(rate, 'f', 0, 64) + " #/sec " + strconv.FormatFloat(float64(el.Microseconds())/1000, 'f', 3, 64) + " net-ms", nil
}

func cmdPid(in *Interp, c *Call) (string, error) {
	if len(c.Args) > 2 {
		return "", wrongArgs("pid ?channelId?")
	}
	return strconv.Itoa(os.Getpid()), nil
}

func cmdPwd(in *Interp, c *Call) (string, error) {
	if len(c.Args) != 1 {
		return "", wrongArgs("pwd")
	}
	d, err := os.Getwd()
	if err != nil {
		return "", errorf("error getting working directory name: %v", err)
	}
	return d, nil
}

func cmdLpop(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgs("lpop listvar ?index?")
	}
	cur, err := in.GetVar(c.Args[1])
	if err != nil {
		return "", err
	}
	l, err := SplitList(cur)
	if err != nil {
		return "", err
	}
	idxs := c.Args[2:]
	if len(idxs) == 0 {
		if len(l) == 0 {
			e := errorf("index \"end\" out of range")
			e.ErrorCode = "TCL VALUE INDEX OUTOFRANGE"
			return "", e
		}
		v := l[len(l)-1]
		return v, in.SetVar(c.Args[1], JoinList(l[:len(l)-1]))
	}
	// A path of indices pops from a nested list.
	var walk func(list []string, path []string) (string, []string, error)
	walk = func(list []string, path []string) (string, []string, error) {
		i, err := parseIndex(path[0], len(list))
		if err != nil {
			return "", nil, err
		}
		if i < 0 || i >= len(list) {
			e := errorf("index %q out of range", path[0])
			e.ErrorCode = "TCL VALUE INDEX OUTOFRANGE"
			return "", nil, e
		}
		if len(path) == 1 {
			return list[i], append(append([]string{}, list[:i]...), list[i+1:]...), nil
		}
		inner, err := SplitList(list[i])
		if err != nil {
			return "", nil, err
		}
		v, rest, err := walk(inner, path[1:])
		if err != nil {
			return "", nil, err
		}
		out := append([]string{}, list...)
		out[i] = JoinList(rest)
		return v, out, nil
	}
	path := idxs
	if len(idxs) == 1 {
		if p, err := SplitList(idxs[0]); err == nil && len(p) > 1 {
			path = p
		}
	}
	v, rest, err := walk(l, path)
	if err != nil {
		return "", err
	}
	return v, in.SetVar(c.Args[1], JoinList(rest))
}

func registerTime(in *Interp) {
	in.Register("time", cmdTime)
	in.Register("timerate", cmdTimerate)
	in.Register("pid", cmdPid)
	in.Register("pwd", cmdPwd)
	in.Register("lpop", cmdLpop)
}
