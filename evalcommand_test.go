package tickle

import (
	"testing"

	"github.com/jfetkotto/tickle/diag"
	"github.com/jfetkotto/tickle/parse"
)

// evalEach runs a file's commands one at a time and returns the errors.
func evalEach(in *Interp, file, text string) (errs []*Exception) {
	s, _ := parse.Parse(file, text)
	in.Register("drive", func(in *Interp, c *Call) (string, error) {
		for _, cmd := range s.Commands {
			if _, err := in.EvalCommand(cmd); err != nil {
				if e, ok := err.(*Exception); ok {
					errs = append(errs, e)
				}
			}
		}
		return "", nil
	})
	_, _ = in.EvalFile(file, "drive")
	return errs
}

func TestEvalCommand(t *testing.T) {
	in := New(Options{})
	var at []diag.Position
	in.Register("here", func(in *Interp, c *Call) (string, error) {
		at = append(at, c.Pos)
		return "", nil
	})
	errs := evalEach(in, "f.tcl", "set a 1\nnope; here\nproc p {} {\n  here\n  nope\n}\np\nset b [expr {$a + 1}]\n")
	if v, err := in.GetVar("b"); err != nil || v != "2" {
		t.Errorf("b = %q, %v", v, err)
	}
	if len(errs) != 2 || errs[0].Pos.Line != 1 || errs[1].Pos.Line != 4 || errs[1].Pos.File != "f.tcl" {
		t.Errorf("errors = %+v", errs)
	}
	if len(at) != 2 || at[0].Line != 1 || at[0].Character != 6 || at[1].Line != 3 || at[1].Character != 2 {
		t.Errorf("positions = %+v", at)
	}
	if r, err := in.EvalCommand(nil); r != "" || err != nil {
		t.Errorf("nil command: %q, %v", r, err)
	}
	if r, err := in.EvalCommand(&parse.Command{}); r != "" || err != nil {
		t.Errorf("empty command: %q, %v", r, err)
	}
}

func FuzzEvalCommand(f *testing.F) {
	f.Add("set a 1\nnope\nproc p {} {error x}\np\n")
	f.Add("foreach x {1 2} {set $x\n}; a {b\nset c [d\n")
	f.Fuzz(func(t *testing.T, src string) {
		evalEach(New(Options{MaxSteps: 2000}), "f.tcl", src)
	})
}
