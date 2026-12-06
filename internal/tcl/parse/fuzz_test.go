package parse

import (
	"testing"
	"unicode/utf8"
)

func FuzzParseNeverPanics(f *testing.F) {
	for _, s := range []string{
		"", "set a 1", "a {b {c} d}", `a "b $c [d]"`, "a [b [c", "a ${b", "a $b(c",
		"# c \\\n x\na", "a {*}$b", `\x41é\101`, "a {b}c", "\xff\xfe", "a;b;;c\n\n",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		s, ds := Parse("f.tcl", src)
		if s == nil {
			t.Fatal("nil script")
		}
		for _, d := range ds {
			if d.Range.Line < 0 || d.Range.Character < 0 {
				t.Fatalf("negative position in %v", d)
			}
		}
		_ = Dump(s)
		if utf8.ValidString(src) {
			// Positions must stay inside the text.
			var check func(*Script)
			check = func(s *Script) {
				for _, c := range s.Commands {
					if c.Pos.EndLine < c.Pos.Line {
						t.Fatalf("backwards range %+v", c.Pos)
					}
					for _, w := range c.Words {
						for _, p := range w.Parts {
							if cs, ok := p.(*CommandSub); ok {
								check(cs.Script)
							}
						}
					}
				}
			}
			check(s)
		}
	})
}
