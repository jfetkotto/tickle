package diag

import "fmt"

// Position is a span in one file, shared by diagnostics and by the Tcl and
// UPF trees and models. Lines and columns are zero-based and columns count
// UTF-16 code units, so a position can be handed to a language server
// unchanged.
// EndLine and EndCharacter are exclusive. A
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
