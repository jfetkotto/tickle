package tickle

import (
	"math"
	"math/big"
)

// Tcl 9.1 commands for integer division and float decomposition.

func floatArg(s string) (float64, error) {
	n, ok := parseNumber(s)
	if !ok {
		e := errorf("expected floating-point number but got %q", s)
		e.ErrorCode = "TCL VALUE NUMBER"
		return 0, e
	}
	return n.float(), nil
}

func cmdDivmod(in *Interp, c *Call) (string, error) {
	if len(c.Args) != 3 {
		return "", wrongArgs("divmod dividend divisor")
	}
	x, ok := parseNumber(c.Args[1])
	if !ok || !x.isInt() {
		return "", errorf("dividend must be an integer")
	}
	y, ok := parseNumber(c.Args[2])
	if !ok || !y.isInt() {
		return "", errorf("divisor must be an integer")
	}
	if y.big().Sign() == 0 {
		e := errorf("divide by zero")
		e.ErrorCode = "ARITH DIVZERO {divide by zero}"
		return "", e
	}
	q, r := new(big.Int), new(big.Int)
	q.DivMod(x.big(), y.big(), r)
	// DivMod is Euclidean: make the remainder take the divisor's sign.
	if r.Sign() != 0 && y.big().Sign() < 0 {
		q.Sub(q, big.NewInt(1))
		r.Add(r, y.big())
	}
	return JoinList([]string{bigNum(q).String(), bigNum(r).String()}), nil
}

func cmdFrexp(in *Interp, c *Call) (string, error) {
	if len(c.Args) != 2 {
		return "", wrongArgs("frexp floatValue")
	}
	f, err := floatArg(c.Args[1])
	if err != nil {
		return "", err
	}
	fr, exp := math.Frexp(f)
	return JoinList([]string{formatFloat(fr), ntoa(exp)}), nil
}

func cmdModf(in *Interp, c *Call) (string, error) {
	if len(c.Args) != 2 {
		return "", wrongArgs("modf floatValue")
	}
	f, err := floatArg(c.Args[1])
	if err != nil {
		return "", err
	}
	ip, fp := math.Modf(f)
	if math.IsInf(f, 0) {
		fp = math.Copysign(0, f)
	}
	return JoinList([]string{formatFloat(ip), formatFloat(fp)}), nil
}

func cmdRemquo(in *Interp, c *Call) (string, error) {
	if len(c.Args) != 3 {
		return "", wrongArgs("remquo dividend divisor")
	}
	x, err := floatArg(c.Args[1])
	if err != nil {
		return "", err
	}
	y, err := floatArg(c.Args[2])
	if err != nil {
		return "", err
	}
	r := math.Remainder(x, y)
	q := 0
	if !math.IsNaN(r) && !math.IsInf(x, 0) && y != 0 && !math.IsInf(y, 0) {
		q = int(math.Round((x - r) / y))
	}
	return JoinList([]string{formatFloat(r), ntoa(q)}), nil
}

func ntoa(i int) string { return bigNum(big.NewInt(int64(i))).String() }
