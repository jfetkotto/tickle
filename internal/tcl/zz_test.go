package tcl

import (
	"os"
	"testing"
)

func TestZZ(t *testing.T) {
	in := New(Options{})
	r, err := in.Eval(os.Getenv("ZZ"))
	out := r
	if err != nil {
		out = "ERR " + err.Error()
	}
	os.WriteFile(os.Getenv("ZOUT"), []byte(out), 0o644)
}
