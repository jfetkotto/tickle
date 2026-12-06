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
		if _, err := in.nonNRE(func() (string, error) { return in.evalBody(c, 1) }); err != nil {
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
			goto opts
		}
	}
opts:
	if len(a) < 1 || len(a) > 3 {
		return "", wrongArgs("timerate ?-direct? ?-calibrate? ?-overhead double? command ?time ?max-count??")
	}
	budget := 1000.0
	if len(a) >= 2 {
		n, err := wideArg(a[1])
		if err != nil {
			return "", err
		}
		budget = float64(n)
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
		if _, err := in.nonNRE(func() (string, error) { return in.Eval(a[0]) }); err != nil {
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

func registerTime(in *Interp) {
	in.Register("time", cmdTime)
	in.Register("timerate", cmdTimerate)
	in.Register("pid", cmdPid)
	in.Register("pwd", cmdPwd)
}
