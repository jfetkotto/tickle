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
	// Tcl stops at the first syntax error: only a missing closer means the
	// command is unfinished.
	if len(ds) > 0 {
		switch ds[0].Message {
		case "missing close-brace", "missing close-quote", "missing close-bracket", "missing close-brace for variable name":
			return false
		case "missing close-paren in array index":
			if i := strings.LastIndex(s, "("); i >= 0 && strings.Contains(s[i:], `"`) {
				return true
			}
			return false
		default:
			return true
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
