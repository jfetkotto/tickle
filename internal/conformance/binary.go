package conformance

import (
	"encoding/binary"
	"math"
	"strconv"

	"github.com/jfetkotto/upfparse/internal/tcl"
)

// A tiny "binary" for the Tcl test files: only what expr.test needs to find
// out the machine's floating point layout (format of doubles, scan of
// doubles and signed bytes). It is part of the test shim, not the interpreter.
func installBinary(in *tcl.Interp) {
	in.Register("binary", func(in *tcl.Interp, c *tcl.Call) (string, error) {
		if len(c.Args) < 2 {
			return "", &tcl.Exception{Code: tcl.CodeError, Value: "wrong # args: should be \"binary subcommand ?arg ...?\""}
		}
		switch c.Args[1] {
		case "format":
			if len(c.Args) >= 3 && c.Args[2] == "dd" && len(c.Args) == 5 {
				var out []rune
				for _, a := range c.Args[3:] {
					f, _ := strconv.ParseFloat(a, 64)
					var b [8]byte
					binary.LittleEndian.PutUint64(b[:], math.Float64bits(f))
					for _, x := range b {
						out = append(out, rune(x))
					}
				}
				return string(out), nil
			}
		case "scan":
			if len(c.Args) == 5 {
				data := []rune(c.Args[2])
				switch c.Args[3] {
				case "d":
					var b [8]byte
					for i := 0; i < 8 && i < len(data); i++ {
						b[i] = byte(data[i])
					}
					f := math.Float64frombits(binary.LittleEndian.Uint64(b[:]))
					if err := in.SetVar(c.Args[4], tcl.FormatFloat(f)); err != nil {
						return "", err
					}
					return "1", nil
				case "c*":
					var l []string
					for _, r := range data {
						l = append(l, strconv.Itoa(int(int8(byte(r)))))
					}
					if err := in.SetVar(c.Args[4], tcl.JoinList(l)); err != nil {
						return "", err
					}
					return "1", nil
				}
			}
		}
		return "", &tcl.Exception{Code: tcl.CodeError, Value: "binary: unsupported in the test shim"}
	})
}
