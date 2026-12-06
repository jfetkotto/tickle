// Package utf16 counts UTF-16 code units, the column unit upfparse reports
// positions in so they can go straight to a language server.
package utf16

// Width returns the number of UTF-16 code units needed to encode r.
func Width(r rune) int {
	if r >= 0x10000 {
		return 2
	}
	return 1
}

// Len returns the number of UTF-16 code units in s.
func Len(s string) int {
	n := 0
	for _, r := range s {
		n += Width(r)
	}
	return n
}
