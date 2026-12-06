package parse

import (
	"fmt"
	"strings"
)

// Dump renders s as a compact s-expression, for tests and debugging:
//
//	(cmd (bare "set") (bare "x" "1") (quoted "a" $b [ (cmd ...) ]))
//
// A word shows its kind, then its parts: a quoted string for literal text,
// $name or $name(...) for a variable, and [ ... ] for a command
// substitution. {*} marks an expanded word.
func Dump(s *Script) string {
	var sb strings.Builder
	dumpScript(&sb, s)
	return sb.String()
}

func dumpScript(sb *strings.Builder, s *Script) {
	for i, c := range s.Commands {
		if i > 0 {
			sb.WriteByte(' ')
		}
		sb.WriteString("(cmd")
		for _, w := range c.Words {
			sb.WriteByte(' ')
			dumpWord(sb, w)
		}
		sb.WriteByte(')')
	}
}

func dumpWord(sb *strings.Builder, w *Word) {
	sb.WriteByte('(')
	if w.Expand {
		sb.WriteString("{*}")
	}
	sb.WriteString([...]string{"bare", "quoted", "braced"}[w.Kind])
	dumpParts(sb, w.Parts)
	sb.WriteByte(')')
}

func dumpParts(sb *strings.Builder, parts []Part) {
	for _, p := range parts {
		sb.WriteByte(' ')
		switch p := p.(type) {
		case *Literal:
			fmt.Fprintf(sb, "%q", p.Text)
		case *VarRef:
			sb.WriteString("$" + p.Name)
			if p.HasIndex {
				sb.WriteString("(")
				dumpParts(sb, p.Index)
				sb.WriteString(" )")
			}
		case *CommandSub:
			sb.WriteString("[ ")
			dumpScript(sb, p.Script)
			sb.WriteString(" ]")
		}
	}
}
