// Package parse is the Tcl parser: it turns script text into commands, words
// and the substitutions inside words, following the twelve rules of Tcl(n)
// (the "dodekalogue"). It does not evaluate anything. Variable and command
// substitutions are kept as tree nodes so the interpreter performs them when
// the command runs.
//
// The parser is error tolerant. A problem is recorded as a diag.Diagnostic
// and parsing carries on, so one bad command does not hide the next. Tcl
// itself cannot recover from an unclosed brace, quote or bracket (they run to
// the end of the enclosing text), and neither can this parser; the
// diagnostic points at the opening character.
package parse

import (
	"strings"

	"github.com/jfetkotto/upfparse/diag"
)

// Script is a sequence of commands: a whole file, a braced body, or the
// contents of a [command substitution].
type Script struct {
	Commands []*Command
	Pos      diag.Position
	// BaseLine is the zero-based line the text began on, so a command's line
	// within its own script is Pos.Line - BaseLine + 1.
	BaseLine int
}

// Command is one command: its words, the first of which is the command name.
// A comment is not a command and does not appear.
type Command struct {
	Words []*Word
	Pos   diag.Position
	// Text is the command as written, from its first word to its last.
	Text string
}

// WordKind says how a word was written, which decides what substitution
// applies to it (Tcl(n) rules 4, 5 and 9).
type WordKind int

const (
	// Bare is an unquoted word: variable, command and backslash substitution.
	Bare WordKind = iota
	// Quoted is a "double quoted" word: the same substitutions, and
	// whitespace is part of the word.
	Quoted
	// Braced is a {braced} word: no substitution, except that a backslash
	// followed by a newline becomes a single space.
	Braced
)

// Word is one argument of a command.
type Word struct {
	Kind WordKind
	// Expand is true for a {*}word, whose value the interpreter splits into
	// separate arguments (Tcl(n) rule 5).
	Expand bool
	// Parts are the pieces of the word in order. A braced word has exactly one
	// Literal part, which holds its contents without the braces.
	Parts []Part
	// Raw is the word as written, including quotes, braces and any {*}.
	Raw string
	Pos diag.Position
	// InnerPos is where the contents of a braced or quoted word start (after
	// the opening delimiter), for parsing the contents as a script.
	InnerPos diag.Position
	// Conts are the offsets in a braced word's text where a backslash-newline
	// was turned into a space, so that lines can still be counted when the
	// text is parsed on its own (see ParseAtConts).
	Conts []int
}

// Literal returns the word's text and true when the word has no variable or
// command substitution, so its value is known without evaluating anything.
func (w *Word) Literal() (string, bool) {
	var sb strings.Builder
	for _, p := range w.Parts {
		l, ok := p.(*Literal)
		if !ok {
			return "", false
		}
		sb.WriteString(l.Text)
	}
	return sb.String(), true
}

// Part is a piece of a word: *Literal, *VarRef or *CommandSub.
type Part interface {
	Position() diag.Position
	part()
}

// Literal is text with backslash sequences already resolved.
type Literal struct {
	Text string
	Pos  diag.Position
}

// VarRef is a $variable substitution (Tcl(n) rule 8). A name written as
// ${name} may itself contain "(" and ")": the interpreter splits "a(b)" into
// an array name and an element, as Tcl does. For $name(index) the index is
// parsed into parts here, because it is itself subject to substitution.
type VarRef struct {
	Name string
	// HasIndex is true for $name(index), including an empty index.
	HasIndex bool
	Index    []Part
	Pos      diag.Position
}

// CommandSub is a [command] substitution (Tcl(n) rule 7).
type CommandSub struct {
	Script *Script
	Pos    diag.Position
	// Src is the text between the brackets and BodyPos where it starts.
	Src     string
	BodyPos diag.Position
}

// QuotedString is a "quoted string" part returned by ParseSubst. In a script a
// quoted word is a Word of kind Quoted instead.
type QuotedString struct {
	Parts []Part
}

func (p *QuotedString) Position() diag.Position {
	if len(p.Parts) > 0 {
		return p.Parts[0].Position()
	}
	return diag.Position{}
}
func (*QuotedString) part() {}

func (p *Literal) Position() diag.Position    { return p.Pos }
func (p *VarRef) Position() diag.Position     { return p.Pos }
func (p *CommandSub) Position() diag.Position { return p.Pos }
func (*Literal) part()                        {}
func (*VarRef) part()                         {}
func (*CommandSub) part()                     {}
