// Package source holds the position type shared by every stage of upfparse:
// the Tcl parser, the interpreter, the UPF command layer and the linter.
//
// Lines and columns are zero-based. Columns count UTF-16 code units, so a
// position can be handed to a language server unchanged.
package source

import "fmt"

// Position is a span in one file. EndLine and EndCharacter are exclusive. A
// point (a stage that knows only where something starts) has the end equal
// to the start.
type Position struct {
	File         string
	Line         int
	Character    int
	EndLine      int
	EndCharacter int
}

// String formats p as "file:line:col" with one-based line and column, the
// form compilers print.
func (p Position) String() string {
	return fmt.Sprintf("%s:%d:%d", p.File, p.Line+1, p.Character+1)
}

// IsPoint reports whether p starts and ends at the same place.
func (p Position) IsPoint() bool {
	return p.Line == p.EndLine && p.Character == p.EndCharacter
}

// UTF16Width returns the number of UTF-16 code units needed to encode r.
func UTF16Width(r rune) int {
	if r >= 0x10000 {
		return 2
	}
	return 1
}

// UTF16Len returns the number of UTF-16 code units in s.
func UTF16Len(s string) int {
	n := 0
	for _, r := range s {
		n += UTF16Width(r)
	}
	return n
}
