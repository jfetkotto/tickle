package tcl

import (
	"bytes"
	"os"
	"testing"
)

func TestZZ(t *testing.T) {
	var buf bytes.Buffer
	in := New(Options{Stdout: &buf})
	script := os.Getenv("ZZ")
	if f := os.Getenv("ZF"); f != "" {
		b, _ := os.ReadFile(f)
		script = string(b)
	}
	r, err := in.Eval(script)
	out := buf.String() + r
	if err != nil {
		out += "ERR " + err.Error()
	}
	os.WriteFile(os.Getenv("ZOUT"), []byte(out), 0o644)
}
