package tcl

import (
	"strings"

	"github.com/jfetkotto/upfparse/internal/tcl/parse"
)

// commandComplete reports whether s is a complete command or script, as
// info complete does: no open brace, quote or bracket and no trailing
// backslash continuation.
func commandComplete(s string) bool {
	_, ds := parse.Parse("", s)
	for _, d := range ds {
		switch d.Message {
		case "missing close-brace", "missing close-quote", "missing close-bracket", "missing close-brace for variable name":
			return false
		}
	}
	// A script that ends in a backslash-newline is still being continued.
	n := 0
	t := strings.TrimSuffix(s, "\n")
	if t != s {
		for i := len(t) - 1; i >= 0 && t[i] == '\\'; i-- {
			n++
		}
		if n%2 == 1 {
			return false
		}
	}
	return true
}
