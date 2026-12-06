package tickle

import (
	"strconv"
	"time"
)

var clockSubs = []string{"add", "clicks", "format", "microseconds", "milliseconds", "scan", "seconds"}

// cmdClock implements the clock readings: seconds, milliseconds,
// microseconds and clicks. Formatting and scanning dates need time zone data
// and are not provided.
func cmdClock(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgs("clock subcommand ?arg ...?")
	}
	sub, err := ensembleSub(c.Args[1], clockSubs)
	if err != nil {
		return "", err
	}
	now := time.Now()
	switch sub {
	case "seconds", "milliseconds", "microseconds":
		if len(c.Args) != 2 {
			return "", wrongArgs("clock " + sub)
		}
		switch sub {
		case "seconds":
			return strconv.FormatInt(now.Unix(), 10), nil
		case "milliseconds":
			return strconv.FormatInt(now.UnixMilli(), 10), nil
		}
		return strconv.FormatInt(now.UnixMicro(), 10), nil
	case "clicks":
		if len(c.Args) == 3 {
			switch c.Args[2] {
			case "-milliseconds":
				return strconv.FormatInt(now.UnixMilli(), 10), nil
			case "-microseconds":
				return strconv.FormatInt(now.UnixMicro(), 10), nil
			}
			return "", errorf("bad option %q: must be -microseconds or -milliseconds", c.Args[2])
		}
		if len(c.Args) != 2 {
			return "", wrongArgs("clock clicks ?-switch?")
		}
		return strconv.FormatInt(now.UnixMicro(), 10), nil
	}
	return "", errorf("clock %s is not supported", sub)
}
