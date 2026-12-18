package parse

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/jfetkotto/tickle/diag"
	"github.com/jfetkotto/tickle/internal/utf16"
)

// Parse parses text as a Tcl script. file is used only in positions. It never
// panics, and always returns a non-nil Script.
func Parse(file, text string) (*Script, []diag.Diagnostic) {
	return ParseAt(file, text, 0, 0)
}

// ParseAt is Parse for text that starts at the given zero-based line and
// UTF-16 column of file, such as the body of a braced word (use
// Word.InnerPos). Positions in the result are in file coordinates.
func ParseAt(file, text string, line, character int) (s *Script, ds []diag.Diagnostic) {
	return ParseAtConts(file, text, line, character, nil)
}

// ParseAtConts is ParseAt for the text of a braced word whose backslash-newlines
// were collapsed to spaces at the offsets conts (Word.Conts): each one counts
// as a line break for the positions that come after it.
func ParseAtConts(file, text string, line, character int, conts []int) (s *Script, ds []diag.Diagnostic) {
	p := &parser{file: file, src: text, baseLine: line, baseChar: character, conts: conts}
	p.lineStarts = append(p.lineStarts, 0)
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			p.lineStarts = append(p.lineStarts, i+1)
		}
	}
	defer func() {
		// The invariant is that no entry point panics. This is the backstop; a
		// panic here is a parser bug and is reported as one.
		if r := recover(); r != nil {
			s = &Script{Pos: p.position(0, 0)}
			ds = append(p.diags, diag.Diagnostic{
				Code: diag.CodeInternalError, Severity: diag.Error,
				Range: p.position(0, 0), Message: fmt.Sprint("tcl parser: ", r),
			})
		}
	}()
	s = p.script(false)
	s.BaseLine = line
	return s, p.diags
}

// ParseListAt parses text as the words of a single command (as the text of a
// braced {*} word is), newlines being ordinary separators, so each word has
// its position in the file.
func ParseListAt(file, text string, line, character int, conts []int) (out []*Word) {
	p := &parser{file: file, src: text, baseLine: line, baseChar: character, conts: conts, list: true}
	p.lineStarts = append(p.lineStarts, 0)
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			p.lineStarts = append(p.lineStarts, i+1)
		}
	}
	defer func() {
		if recover() != nil {
			out = nil
		}
	}()
	c := p.command(false)
	if c == nil || !p.eof() || len(p.diags) > 0 {
		return nil
	}
	return c.Words
}

type parser struct {
	conts      []int
	file       string
	src        string
	pos        int
	lineStarts []int
	baseLine   int
	baseChar   int
	diags      []diag.Diagnostic
	// loose skips the check that a quoted word is followed by a separator,
	// for ParseSubst where the text after a string is an operator.
	loose bool
	// list reads the text as the words of one command, newlines included.
	list bool
	// noBackslash, noVars and noCommands turn off the matching substitution,
	// for subst's options.
	noBackslash, noVars, noCommands bool
}

func (p *parser) position(start, end int) diag.Position {
	al, ac := p.lineCol(start)
	bl, bc := p.lineCol(end)
	return diag.Position{File: p.file, Line: al, Character: ac, EndLine: bl, EndCharacter: bc}
}

// lineCol converts a byte offset to a file line and UTF-16 column.
func (p *parser) lineCol(off int) (int, int) {
	if off > len(p.src) {
		off = len(p.src)
	}
	i := sort.Search(len(p.lineStarts), func(i int) bool { return p.lineStarts[i] > off }) - 1
	col := utf16.Len(p.src[p.lineStarts[i]:off])
	line := i + p.baseLine
	if len(p.conts) > 0 {
		line += sort.SearchInts(p.conts, off)
	}
	if i == 0 {
		col += p.baseChar
	}
	return line, col
}

func (p *parser) errorf(start, end int, format string, args ...any) {
	p.diags = append(p.diags, diag.Diagnostic{
		Code: diag.CodeSyntaxError, Severity: diag.Error,
		Range: p.position(start, end), Message: fmt.Sprintf(format, args...),
	})
}

func (p *parser) eof() bool { return p.pos >= len(p.src) }

// isBlank is Tcl's word separator inside a command: not newline, which ends
// the command (Tcl(n) rule 1).
func isBlank(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\f' || c == '\v'
}

// script parses commands until the end of the text or, when inBracket, until
// the "]" that closes a command substitution (left unconsumed).
func (p *parser) script(inBracket bool) *Script {
	s := &Script{BaseLine: p.baseLine}
	start := p.pos
	for {
		p.skipSeparators()
		if p.eof() {
			break
		}
		if inBracket && p.src[p.pos] == ']' {
			break
		}
		if p.src[p.pos] == '#' {
			p.skipComment()
			continue
		}
		if c := p.command(inBracket); c != nil {
			s.Commands = append(s.Commands, c)
		}
	}
	s.Pos = p.position(start, p.pos)
	return s
}

// skipSeparators skips blanks, newlines, semicolons and backslash-newlines
// between commands.
func (p *parser) skipSeparators() {
	for !p.eof() {
		c := p.src[p.pos]
		switch {
		case isBlank(c) || c == '\n' || c == ';':
			p.pos++
		case c == '\\' && p.pos+1 < len(p.src) && p.src[p.pos+1] == '\n':
			p.pos += 2
		default:
			return
		}
	}
}

// skipComment skips a comment, which runs to the end of the line; a
// backslash-newline continues it (Tcl(n) rule 10).
func (p *parser) skipComment() {
	for !p.eof() {
		c := p.src[p.pos]
		if c == '\\' && p.pos+1 < len(p.src) {
			p.pos += 2
			continue
		}
		if c == '\n' {
			return
		}
		p.pos++
	}
}

// command parses the words of one command, which ends at a newline, a ";",
// the end of the text or (inBracket) a "]".
func (p *parser) command(inBracket bool) *Command {
	start := p.pos
	c := &Command{}
	last := start
	for {
		p.skipBlanks()
		if p.eof() {
			break
		}
		ch := p.src[p.pos]
		if ch == '\n' || ch == ';' {
			break
		}
		if inBracket && ch == ']' {
			break
		}
		before := p.pos
		c.Words = append(c.Words, p.word(inBracket))
		if p.pos == before {
			// Defensive: a word must consume input or we would loop forever.
			p.pos++
		}
		last = p.pos
	}
	c.Pos = p.position(start, p.pos)
	if last > len(p.src) {
		last = len(p.src)
	}
	if p.eof() && !inBracket {
		// A command that runs to the end of its script keeps the blanks
		// after its last word, as Tcl reports it.
		last = p.pos
	}
	c.Text = p.src[start:last]
	if len(c.Words) == 0 {
		return nil
	}
	return c
}

func (p *parser) skipBlanks() {
	for !p.eof() {
		c := p.src[p.pos]
		if isBlank(c) || p.list && c == '\n' {
			p.pos++
		} else if c == '\\' && p.pos+1 < len(p.src) && p.src[p.pos+1] == '\n' {
			p.pos += 2
		} else {
			return
		}
	}
}

// atWordEnd reports whether the byte at i ends a bare word.
func (p *parser) atWordEnd(i int, inBracket bool) bool {
	if i >= len(p.src) {
		return true
	}
	c := p.src[i]
	if isBlank(c) || c == '\n' || c == ';' {
		return true
	}
	if inBracket && c == ']' {
		return true
	}
	return c == '\\' && i+1 < len(p.src) && p.src[i+1] == '\n'
}

func (p *parser) word(inBracket bool) *Word {
	w := &Word{}
	start := p.pos
	if strings.HasPrefix(p.src[p.pos:], "{*}") && p.pos+3 < len(p.src) && !p.atWordEnd(p.pos+3, inBracket) {
		w.Expand = true
		p.pos += 3
	}
	switch p.src[p.pos] {
	case '{':
		p.braced(w, inBracket)
	case '"':
		p.quoted(w, inBracket)
	default:
		p.bare(w, inBracket)
	}
	w.Raw = p.src[start:p.pos]
	w.Pos = p.position(start, p.pos)
	return w
}

// braced parses {...}: no substitution, braces nest, a backslash protects the
// next character from being counted, and backslash-newline becomes a space
// (Tcl(n) rule 6).
func (p *parser) braced(w *Word, inBracket bool) {
	w.Kind = Braced
	open := p.pos
	p.pos++
	contentStart := p.pos
	w.InnerPos = p.position(contentStart, contentStart)
	depth := 1
	var sb strings.Builder
	type shrink struct{ src, by int }
	var shrinks []shrink
	for !p.eof() {
		c := p.src[p.pos]
		switch c {
		case '\\':
			if p.pos+1 < len(p.src) {
				if p.src[p.pos+1] == '\n' {
					w.Conts = append(w.Conts, sb.Len())
					sb.WriteByte(' ')
					at := p.pos
					p.pos += 2
					for !p.eof() && (p.src[p.pos] == ' ' || p.src[p.pos] == '\t') {
						p.pos++
					}
					shrinks = append(shrinks, shrink{at, p.pos - at - 1})
					continue
				}
				sb.WriteByte(c)
				sb.WriteByte(p.src[p.pos+1])
				p.pos += 2
				continue
			}
			sb.WriteByte(c)
			p.pos++
		case '{':
			depth++
			sb.WriteByte(c)
			p.pos++
		case '}':
			depth--
			if depth == 0 {
				end := p.pos
				p.pos++
				// Continuations already collapsed by an enclosing word still
				// count as lines inside this one.
				for _, k := range p.conts {
					if k >= contentStart && k < end {
						off := k - contentStart
						for _, sh := range shrinks {
							if sh.src < k {
								off -= sh.by
							}
						}
						w.Conts = append(w.Conts, off)
					}
				}
				sort.Ints(w.Conts)
				w.Parts = []Part{&Literal{Text: sb.String(), Pos: p.position(contentStart, end)}}
				p.checkWordEnd(open, "close-brace", inBracket)
				return
			}
			sb.WriteByte(c)
			p.pos++
		default:
			sb.WriteByte(c)
			p.pos++
		}
	}
	p.errorf(open, open+1, "missing close-brace")
	w.Parts = []Part{&Literal{Text: sb.String(), Pos: p.position(contentStart, p.pos)}}
}

// checkWordEnd reports characters that follow a closing quote or brace
// without a separator (Tcl(n) rules 4 and 6). Parsing carries on, treating
// the stray text as the start of the next word.
func (p *parser) checkWordEnd(open int, what string, inBracket bool) {
	if p.loose {
		return
	}
	if p.atWordEnd(p.pos, inBracket) {
		return
	}
	p.errorf(p.pos, p.pos+1, "extra characters after %s", what)
}

// quoted parses "...": variable, command and backslash substitution, and the
// word ends only at the closing quote (Tcl(n) rule 4).
func (p *parser) quoted(w *Word, inBracket bool) {
	w.Kind = Quoted
	open := p.pos
	p.pos++
	w.InnerPos = p.position(p.pos, p.pos)
	b := &partBuilder{p: p}
	for !p.eof() {
		c := p.src[p.pos]
		if c == '"' {
			b.flush()
			p.pos++
			w.Parts = b.parts
			p.checkWordEnd(open, "close-quote", inBracket)
			return
		}
		p.substitute(b)
	}
	b.flush()
	w.Parts = b.parts
	p.errorf(open, open+1, "missing close-quote")
}

// bare parses an unquoted word, which ends at whitespace, a newline, ";" or
// (inBracket) "]".
func (p *parser) bare(w *Word, inBracket bool) {
	w.Kind = Bare
	w.InnerPos = p.position(p.pos, p.pos)
	b := &partBuilder{p: p}
	for !p.eof() && !p.atWordEnd(p.pos, inBracket) {
		p.substitute(b)
	}
	b.flush()
	w.Parts = b.parts
}

// partBuilder accumulates a word's parts, merging adjacent literal text.
type partBuilder struct {
	p       *parser
	parts   []Part
	text    strings.Builder
	textPos int
	pending bool
}

func (b *partBuilder) addText(s string, at int) {
	if !b.pending {
		b.pending = true
		b.textPos = at
		b.text.Reset()
	}
	b.text.WriteString(s)
}

func (b *partBuilder) flush() {
	if !b.pending {
		return
	}
	b.parts = append(b.parts, &Literal{Text: b.text.String(), Pos: b.p.position(b.textPos, b.p.pos)})
	b.pending = false
}

func (b *partBuilder) add(part Part) {
	b.flush()
	b.parts = append(b.parts, part)
}

// substitute consumes one unit of a bare or quoted word: a $variable, a
// [command], a backslash sequence or one literal character.
func (p *parser) substitute(b *partBuilder) {
	c := p.src[p.pos]
	if (c == '$' && p.noVars) || (c == '[' && p.noCommands) || (c == '\\' && p.noBackslash) {
		b.addText(string(c), p.pos)
		p.pos++
		return
	}
	switch c {
	case '$':
		if v := p.variable(); v != nil {
			b.add(v)
			return
		}
		b.addText("$", p.pos-1)
	case '[':
		start := p.pos
		p.pos++
		sub := p.script(true)
		bodyEnd := p.pos
		if p.eof() {
			p.errorf(start, start+1, "missing close-bracket")
		} else {
			p.pos++ // the ]
		}
		b.add(&CommandSub{Script: sub, Pos: p.position(start, p.pos), Src: p.src[start+1 : bodyEnd], BodyPos: p.position(start+1, start+1)})
	case '\\':
		at := p.pos
		b.addText(p.backslash(), at)
	default:
		_, size := utf8.DecodeRuneInString(p.src[p.pos:])
		b.addText(p.src[p.pos:p.pos+size], p.pos)
		p.pos += size
	}
}

func isNameByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}

// variable parses a $-substitution; p.pos is at the "$". It returns nil, with
// the "$" consumed, when the "$" is not followed by a name, in which case Tcl
// treats it as a literal dollar sign (Tcl(n) rule 8).
func (p *parser) variable() *VarRef {
	start := p.pos
	p.pos++
	if p.eof() {
		return nil
	}
	if p.src[p.pos] == '{' {
		close := strings.IndexByte(p.src[p.pos+1:], '}')
		if close < 0 {
			p.errorf(start, start+2, "missing close-brace for variable name")
			name := p.src[p.pos+1:]
			p.pos = len(p.src)
			return &VarRef{Name: name, Pos: p.position(start, p.pos)}
		}
		name := p.src[p.pos+1 : p.pos+1+close]
		p.pos += close + 2
		return &VarRef{Name: name, Pos: p.position(start, p.pos)}
	}
	nameStart := p.pos
	for !p.eof() {
		c := p.src[p.pos]
		if isNameByte(c) {
			p.pos++
		} else if c == ':' && strings.HasPrefix(p.src[p.pos:], "::") {
			for !p.eof() && p.src[p.pos] == ':' {
				p.pos++
			}
		} else if c >= utf8.RuneSelf {
			// Non-ASCII letters are allowed in names by Tcl.
			p.pos++
		} else {
			break
		}
	}
	if p.pos == nameStart {
		return nil
	}
	v := &VarRef{Name: p.src[nameStart:p.pos]}
	if !p.eof() && p.src[p.pos] == '(' {
		open := p.pos
		p.pos++
		v.HasIndex = true
		b := &partBuilder{p: p}
		closed := false
		for !p.eof() {
			if p.src[p.pos] == ')' {
				p.pos++
				closed = true
				break
			}
			p.substitute(b)
		}
		b.flush()
		v.Index = b.parts
		if !closed {
			p.errorf(open, open+1, "missing close-paren in array index")
		}
	}
	v.Pos = p.position(start, p.pos)
	return v
}

// backslash resolves the backslash sequence at p.pos and advances past it
// (Tcl(n) rule 9).
func (p *parser) backslash() string {
	p.pos++ // the backslash
	if p.eof() {
		return "\\"
	}
	c := p.src[p.pos]
	switch c {
	case 'a':
		p.pos++
		return "\a"
	case 'b':
		p.pos++
		return "\b"
	case 'f':
		p.pos++
		return "\f"
	case 'n':
		p.pos++
		return "\n"
	case 'r':
		p.pos++
		return "\r"
	case 't':
		p.pos++
		return "\t"
	case 'v':
		p.pos++
		return "\v"
	case '\n':
		// Backslash-newline and the blanks after it become one space.
		p.pos++
		for !p.eof() && (p.src[p.pos] == ' ' || p.src[p.pos] == '\t') {
			p.pos++
		}
		return " "
	case 'x':
		// Two digits at most.
		n, digits := p.hex(p.pos+1, 2)
		if digits == 0 {
			p.pos++
			return "x"
		}
		p.pos += 1 + digits
		return string(rune(n & 0xFF))
	case 'u':
		n, digits := p.hex(p.pos+1, 4)
		if digits == 0 {
			p.pos++
			return "u"
		}
		p.pos += 1 + digits
		return runeString(n)
	case 'U':
		// Up to eight digits, but never past the last code point. Tcl 8.6
		// keeps characters in 16 bits, so a value above U+FFFF becomes U+FFFD.
		n, digits := 0, 0
		for digits < 8 && p.pos+1+digits < len(p.src) {
			d := hexVal(p.src[p.pos+1+digits])
			if d < 0 || n<<4|d > 0x10FFFF {
				break
			}
			n = n<<4 | d
			digits++
		}
		if digits == 0 {
			p.pos++
			return "U"
		}
		p.pos += 1 + digits
		if n > 0xFFFF {
			n = 0xFFFD
		}
		return runeString(n)
	}
	if c >= '0' && c <= '7' {
		// Up to three digits, but a third digit that would take the value
		// past \377 is left as ordinary text (as tclsh does).
		n, i := 0, 0
		for i < 3 && p.pos+i < len(p.src) && p.src[p.pos+i] >= '0' && p.src[p.pos+i] <= '7' {
			next := n*8 + int(p.src[p.pos+i]-'0')
			if next > 0377 {
				break
			}
			n = next
			i++
		}
		p.pos += i
		return string(rune(n & 0xFF))
	}
	_, size := utf8.DecodeRuneInString(p.src[p.pos:])
	s := p.src[p.pos : p.pos+size]
	p.pos += size
	return s
}

// hex reads up to max hex digits (all of them when max is negative) from
// offset i and returns the value and the number of digits.
func (p *parser) hex(i, max int) (int, int) {
	n, digits := 0, 0
	for i+digits < len(p.src) && (max < 0 || digits < max) {
		d := hexVal(p.src[i+digits])
		if d < 0 {
			break
		}
		n = n<<4 | d
		if n > 0x10FFFF*16 {
			n &= 0xFFFFFFF
		}
		digits++
	}
	return n, digits
}

func hexVal(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

func runeString(n int) string {
	if n < 0 || n > utf8.MaxRune {
		return string(utf8.RuneError)
	}
	if n >= 0xD800 && n < 0xE000 {
		// A lone surrogate has no UTF-8 form; it is kept as a private-use
		// character so it stays one character in every string operation.
		return string(rune(0x10F800 + n - 0xD800))
	}
	return string(rune(n))
}

// ParseSubst parses the single substitution that starts at text[start]: a
// $variable, a [command] or a "quoted string" (the three things expr finds
// inside an expression). It returns the part, the offset just past it, and
// any diagnostics. For a "$" that does not start a variable it returns a
// Literal "$". The part's positions are relative to text.
func ParseSubst(file, text string, start int) (part Part, end int, ds []diag.Diagnostic) {
	return ParseSubstAt(file, text, start, 0, 0, nil)
}

// ParseSubstAt is ParseSubst for text that starts at the given position (see
// ParseAtConts for conts).
func ParseSubstAt(file, text string, start, line, character int, conts []int) (part Part, end int, ds []diag.Diagnostic) {
	p := &parser{file: file, src: text, pos: start, loose: true, baseLine: line, baseChar: character, conts: conts}
	p.lineStarts = append(p.lineStarts, 0)
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			p.lineStarts = append(p.lineStarts, i+1)
		}
	}
	defer func() {
		if r := recover(); r != nil {
			part, end = &Literal{Text: ""}, len(text)
			ds = append(p.diags, diag.Diagnostic{Code: diag.CodeInternalError, Severity: diag.Error, Message: fmt.Sprint("tcl parser: ", r)})
		}
	}()
	switch {
	case start >= len(text):
		return &Literal{}, start, nil
	case text[start] == '$':
		if v := p.variable(); v != nil {
			return v, p.pos, p.diags
		}
		return &Literal{Text: "$"}, p.pos, p.diags
	case text[start] == '[':
		p.pos++
		sub := p.script(true)
		bodyEnd := p.pos
		if p.eof() {
			p.errorf(start, start+1, "missing close-bracket")
		} else {
			p.pos++
		}
		return &CommandSub{Script: sub, Pos: p.position(start, p.pos), Src: p.src[start+1 : bodyEnd], BodyPos: p.position(start+1, start+1)}, p.pos, p.diags
	case text[start] == '"':
		w := &Word{}
		p.quoted(w, false)
		return &QuotedString{Parts: w.Parts}, p.pos, p.diags
	}
	return &Literal{}, start, nil
}

// Backslash resolves the backslash sequence in text that starts at text[i]
// (which must be the backslash) and returns the replacement text and the
// offset just past the sequence. List parsing uses it for elements that are
// not in braces.
func Backslash(text string, i int) (string, int) {
	p := &parser{src: text, pos: i}
	s := p.backslash()
	return s, p.pos
}

// SubstOptions turn off parts of ParseTemplate, matching subst's switches.
type SubstOptions struct {
	NoBackslashes, NoCommands, NoVariables bool
}

// ParseTemplate parses text the way subst reads it: the whole text is one
// word in which $variables, [commands] and backslash sequences are
// substituted and everything else, quotes included, is literal.
func ParseTemplate(file, text string, opt SubstOptions) ([]Part, []diag.Diagnostic) {
	return ParseTemplateAt(file, text, opt, 0, 0, nil)
}

// ParseTemplateAt is ParseTemplate for text that starts at the given position
// (see ParseAtConts for conts).
func ParseTemplateAt(file, text string, opt SubstOptions, line, character int, conts []int) ([]Part, []diag.Diagnostic) {
	p := &parser{file: file, src: text, baseLine: line, baseChar: character, conts: conts, loose: true, noBackslash: opt.NoBackslashes, noVars: opt.NoVariables, noCommands: opt.NoCommands}
	p.lineStarts = append(p.lineStarts, 0)
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			p.lineStarts = append(p.lineStarts, i+1)
		}
	}
	b := &partBuilder{p: p}
	for !p.eof() {
		p.substitute(b)
	}
	b.flush()
	return b.parts, p.diags
}
