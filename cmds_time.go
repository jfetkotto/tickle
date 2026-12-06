package tickle

import (
	"os"
	"strconv"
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
	in.Register("pid", cmdPid)
	in.Register("pwd", cmdPwd)
}
