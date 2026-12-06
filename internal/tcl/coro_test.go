package tcl

import (
	"os/exec"
	"testing"
)

var coroScripts = []string{
	`proc gen {} {yield 1; yield 2; return 3}; coroutine g gen; list [g] [g] [info commands g]`,
	`coroutine c apply {{} {set x [yield a]; yield $x$x; set y [yield]; list done $y}}; list [c b] [c] [c z] [info commands c]`,
	`coroutine c apply {{} {yield [info coroutine]}}`,
	`yield`,
	`coroutine c apply {{} {yieldto string toupper hi}}`,
	`coroutine c apply {{} {list [yieldto return -level 0 X] }}; c q w`,
	`coroutine c apply {{} {yield 1; yield 2}}; rename c {}; info commands c`,
	`proc a {} {tailcall b 1 2}; proc b {x y} {expr {$x+$y}}; a`,
	`coroutine c apply {{} {catch {yield 1} m; list $m}}; c ok`,
	`coroutine c apply {{} {error boom}}`,
	`coroutine c apply {{} {yield}}; c 1 2`,
	`coroutine c apply {{} {upvar #0 gv v; yield; set v 5}}; c; set gv`,
}

func TestCoroutinesAgainstTclsh(t *testing.T) {
	if _, err := exec.LookPath("tclsh"); err != nil {
		t.Skip("tclsh not installed")
	}
	for _, s := range coroScripts {
		want := tclsh(t, s)
		if got := run(s); got != want {
			t.Errorf("%s\n   ours:  %q\n   tclsh: %q", s, got, want)
		}
	}
}
