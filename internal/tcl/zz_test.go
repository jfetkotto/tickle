package tcl

import (
	"bytes"
	"os"
	"testing"
)

func TestZZ(t *testing.T) {
	var buf bytes.Buffer
	in := New(Options{Stdout: &buf})
	b, _ := os.ReadFile(os.Getenv("ZF"))
	r, err := in.Eval(string(b))
	out := buf.String() + r
	if err != nil {
		out += "ERR " + err.Error()
	}
	os.WriteFile("/tmp/ours.txt", []byte(out), 0o644)
}
