package parse

import (
	"strings"
	"testing"
)

func TestParseShapes(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"empty", "", ""},
		{"blank lines", "\n\n  \n", ""},
		{"one command", "set x 1", `(cmd (bare "set") (bare "x") (bare "1"))`},
		{"semicolon", "a;b", `(cmd (bare "a")) (cmd (bare "b"))`},
		{"newline", "a\nb", `(cmd (bare "a")) (cmd (bare "b"))`},
		{"comment", "# hi\na", `(cmd (bare "a"))`},
		{"comment continued", "# hi \\\nstill\na", `(cmd (bare "a"))`},
		{"hash mid command is a word", "a #b", `(cmd (bare "a") (bare "#b"))`},
		{"hash after semicolon is a comment", "a; # c\nb", `(cmd (bare "a")) (cmd (bare "b"))`},
		{"braced", "if {$a} {b c}", `(cmd (bare "if") (braced "$a") (braced "b c"))`},
		{"nested braces", "x {a {b} c}", `(cmd (bare "x") (braced "a {b} c"))`},
		{"braced backslash brace", `x {a \} b}`, `(cmd (bare "x") (braced "a \\} b"))`},
		{"braced continuation", "x {a \\\n   b}", `(cmd (bare "x") (braced "a  b"))`},
		{"quoted", `puts "a b"`, `(cmd (bare "puts") (quoted "a b"))`},
		{"quoted subst", `puts "a $b [c] d"`, `(cmd (bare "puts") (quoted "a " $b " " [ (cmd (bare "c")) ] " d"))`},
		{"quoted semicolon", `puts "a;b"`, `(cmd (bare "puts") (quoted "a;b"))`},
		{"var", "puts $a", `(cmd (bare "puts") (bare $a))`},
		{"var braced", "puts ${a b}", `(cmd (bare "puts") (bare $a b))`},
		{"var array", "puts $a(1)", `(cmd (bare "puts") (bare $a( "1" )))`},
		{"var array subst", "puts $a($i)", `(cmd (bare "puts") (bare $a( $i )))`},
		{"var namespace", "puts $::a::b", `(cmd (bare "puts") (bare $::a::b))`},
		{"var then text", "puts $a.b", `(cmd (bare "puts") (bare $a ".b"))`},
		{"lone dollar", "puts $ x", `(cmd (bare "puts") (bare "$") (bare "x"))`},
		{"dollar before bracket", "puts $[a]", `(cmd (bare "puts") (bare "$" [ (cmd (bare "a")) ]))`},
		{"command sub", "set x [expr 1]", `(cmd (bare "set") (bare "x") (bare [ (cmd (bare "expr") (bare "1")) ]))`},
		{"nested command sub", "a [b [c]]", `(cmd (bare "a") (bare [ (cmd (bare "b") (bare [ (cmd (bare "c")) ])) ]))`},
		{"bracket in braces is text", "a {[b]}", `(cmd (bare "a") (braced "[b]"))`},
		{"semicolon in command sub", "a [b; c]", `(cmd (bare "a") (bare [ (cmd (bare "b")) (cmd (bare "c")) ]))`},
		{"expand", "a {*}$l", `(cmd (bare "a") ({*}bare $l))`},
		{"expand braced", "a {*}{b c}", `(cmd (bare "a") ({*}braced "b c"))`},
		{"expand needs a word", "a {*} b", `(cmd (bare "a") (braced "*") (bare "b"))`},
		{"backslash escapes", `a \n\t\\\$`, `(cmd (bare "a") (bare "\n\t\\$"))`},
		{"backslash octal and hex", `a \101\x42\x43`, `(cmd (bare "a") (bare "ABC"))`},
		{"hex is two digits", `a \x42C`, `(cmd (bare "a") (bare "BC"))`},
		{"backslash unicode", "a \\u00e9\\U0001F600", "(cmd (bare \"a\") (bare \"é\uFFFD\"))"},
		{"backslash newline separates", "a \\\n b", `(cmd (bare "a") (bare "b"))`},
		{"backslash newline in quotes", "a \"x\\\n   y\"", `(cmd (bare "a") (quoted "x y"))`},
		{"unknown escape", `a \q`, `(cmd (bare "a") (bare "q"))`},
		{"close bracket in toplevel word", "a ]", `(cmd (bare "a") (bare "]"))`},
		{"quote mid word is literal", `a b"c`, `(cmd (bare "a") (bare "b\"c"))`},
		{"brace mid word is literal", "a b{c", `(cmd (bare "a") (bare "b{c"))`},
		{"unicode", "puts é", `(cmd (bare "puts") (bare "é"))`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, ds := Parse("t.tcl", c.src)
			if len(ds) != 0 {
				t.Fatalf("unexpected diagnostics: %v", ds)
			}
			if got := Dump(s); got != c.want {
				t.Errorf("Dump =\n %s\nwant\n %s", got, c.want)
			}
		})
	}
}

func TestParseErrors(t *testing.T) {
	cases := []struct {
		name, src, msg, want string
	}{
		{"open brace", "a {b", "missing close-brace", `(cmd (bare "a") (braced "b"))`},
		{"open quote", `a "b`, "missing close-quote", `(cmd (bare "a") (quoted "b"))`},
		{"open bracket", "a [b", "missing close-bracket", `(cmd (bare "a") (bare [ (cmd (bare "b")) ]))`},
		{"after brace", "a {b}c d", "extra characters after close-brace", `(cmd (bare "a") (braced "b") (bare "c") (bare "d"))`},
		{"after quote", `a "b"c`, "extra characters after close-quote", `(cmd (bare "a") (quoted "b") (bare "c"))`},
		{"open var brace", "a ${b", "missing close-brace for variable name", `(cmd (bare "a") (bare $b))`},
		{"open index", "a $b(c", "missing close-paren", `(cmd (bare "a") (bare $b( "c" )))`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, ds := Parse("t.tcl", c.src)
			if len(ds) != 1 || !strings.Contains(ds[0].Message, c.msg) {
				t.Fatalf("diagnostics = %v, want one containing %q", ds, c.msg)
			}
			if got := Dump(s); got != c.want {
				t.Errorf("Dump =\n %s\nwant\n %s", got, c.want)
			}
		})
	}
}

func TestPositions(t *testing.T) {
	src := "set a 1\nputs \"é 😀\" $b\n"
	s, _ := Parse("f.tcl", src)
	if len(s.Commands) != 2 {
		t.Fatalf("commands = %d", len(s.Commands))
	}
	c := s.Commands[1]
	if c.Pos.Line != 1 || c.Pos.Character != 0 {
		t.Errorf("command pos = %+v", c.Pos)
	}
	q := c.Words[1]
	if q.Pos.Character != 5 || q.Pos.EndCharacter != 5+1+1+1+2+1 {
		t.Errorf("quoted word pos = %+v", q.Pos)
	}
	v := c.Words[2]
	if v.Pos.Character != 12 {
		t.Errorf("var word start = %d, want 12 (emoji is two UTF-16 units)", v.Pos.Character)
	}
	if v.Pos.File != "f.tcl" {
		t.Errorf("file = %q", v.Pos.File)
	}
}

func TestParseAtOffsetsBody(t *testing.T) {
	s, _ := Parse("f.tcl", "if {1} {\n  puts x\n}\n")
	body := s.Commands[0].Words[2]
	inner, _ := body.Literal()
	b, ds := ParseAt("f.tcl", inner, body.InnerPos.Line, body.InnerPos.Character)
	if len(ds) != 0 {
		t.Fatal(ds)
	}
	p := b.Commands[0].Pos
	if p.Line != 1 || p.Character != 2 {
		t.Errorf("body command at %d:%d, want 1:2", p.Line, p.Character)
	}
}

func TestLiteral(t *testing.T) {
	s, _ := Parse("t", `a b"c" $d`)
	if v, ok := s.Commands[0].Words[1].Literal(); !ok || v != `b"c"` {
		t.Errorf("Literal = %q, %v", v, ok)
	}
	if _, ok := s.Commands[0].Words[2].Literal(); ok {
		t.Error("a word with a variable is not literal")
	}
}

func TestEveryCommandAdvances(t *testing.T) {
	// Pathological text must terminate and keep later commands.
	s, ds := Parse("t", "a }\n{\nb\n")
	if len(ds) == 0 {
		t.Fatal("expected a diagnostic for the unclosed brace")
	}
	if len(s.Commands) < 1 {
		t.Fatal("commands before the error must survive")
	}
}
