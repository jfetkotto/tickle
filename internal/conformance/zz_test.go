package conformance

import (
	"os"
	"testing"
)

func TestZZ(t *testing.T) {
	body, _ := os.ReadFile(os.Getenv("ZT"))
	res := RunTclFile("zz.test", string(body))
	for _, f := range res.Failures {
		t.Log("FAIL", f)
	}
	t.Log(res.Passed, res.Failed)
}
