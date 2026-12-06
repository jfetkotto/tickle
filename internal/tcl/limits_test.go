package tcl

import (
	"strings"
	"testing"
)

func TestStepLimit(t *testing.T) {
	in := New(Options{MaxSteps: 1000})
	_, err := in.Run("while 1 {}")
	if err == nil || !strings.Contains(err.Error(), "step limit") {
		t.Errorf("err = %v, want a step limit error", err)
	}
}

func TestDepthLimit(t *testing.T) {
	in := New(Options{MaxDepth: 50})
	_, err := in.Run("proc f {} {f}; f")
	if err == nil || !strings.Contains(err.Error(), "too many nested evaluations") {
		t.Errorf("err = %v", err)
	}
}

func TestNoDangerousCommands(t *testing.T) {
	in := New(Options{})
	for _, name := range []string{"exec", "open", "socket", "file", "cd", "exit", "load", "glob"} {
		if _, ok := in.cmds[name]; ok {
			t.Errorf("command %q must not exist in the sandbox", name)
		}
	}
}

func TestErrorPosition(t *testing.T) {
	in := New(Options{File: "a.tcl"})
	_, err := in.Run("set a 1\nif {1} {\n  nosuch\n}\n")
	e, ok := err.(*Exception)
	if !ok {
		t.Fatalf("err = %v", err)
	}
	if e.Pos.File != "a.tcl" || e.Pos.Line != 2 || e.Pos.Character != 2 {
		t.Errorf("error at %+v, want a.tcl 2:2", e.Pos)
	}
}

func TestProcBodyPosition(t *testing.T) {
	in := New(Options{File: "a.tcl"})
	var lines []int
	in.Register("mark", func(in *Interp, c *Call) (string, error) {
		lines = append(lines, c.Pos.Line)
		return "", nil
	})
	if _, err := in.Run("proc p {} {\n  mark\n  foreach x {1 2} {\n    mark\n  }\n}\np\n"); err != nil {
		t.Fatal(err)
	}
	want := []int{1, 3, 3}
	if len(lines) != 3 || lines[0] != want[0] || lines[1] != want[1] || lines[2] != want[2] {
		t.Errorf("lines = %v, want %v", lines, want)
	}
}

func TestSourceThroughResolver(t *testing.T) {
	in := New(Options{File: "main.tcl", Resolver: mapResolver{"lib.tcl": "set loaded yes"}})
	r, err := in.Run("source lib.tcl; set loaded")
	if err != nil || r != "yes" {
		t.Errorf("= %q, %v", r, err)
	}
	if _, err := New(Options{}).Run("source lib.tcl"); err == nil {
		t.Error("source without a resolver must fail")
	}
}

type mapResolver map[string]string

func (m mapResolver) ReadFile(path, from string) (string, string, error) {
	if s, ok := m[path]; ok {
		return s, path, nil
	}
	return "", "", errorf("not found")
}

func TestHostCommandAndData(t *testing.T) {
	in := New(Options{})
	in.Register("double", func(in *Interp, c *Call) (string, error) {
		n, _ := parseNumber(c.Args[1])
		return arith("*", n, intNum(2)).n.String(), nil
	})
	if r, _ := in.Run("double 21"); r != "42" {
		t.Errorf("double 21 = %q", r)
	}
}

func FuzzEvalNeverPanics(f *testing.F) {
	for _, s := range differential {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, script string) {
		in := New(Options{MaxSteps: 2000, MaxDepth: 40})
		_, _ = in.Run(script)
	})
}
