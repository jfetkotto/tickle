package tickle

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

var miscScripts = []string{
	`encoding convertto utf-8 "\u00e9"`, `encoding convertfrom utf-8 "\xc3\xa9"`, `encoding convertto ascii "\u00e9"`,
	`encoding convertto -profile replace ascii "a\u00e9b"`, `encoding convertfrom -profile replace ascii "\xc3"`,
	`encoding convertto -failindex i ascii "ab\u00e9"`, `encoding convertto utf-16le A`, `encoding convertto utf-32be A`,
	`encoding convertto cp1252 "\u20ac"`, `encoding convertfrom iso8859-1 "\xe9"`, `encoding convertto bogus x`,
	`set l {a b c}; list [lpop l] $l`, `set l {a {b c} d}; list [lpop l 1] $l`, `set l {}; lpop l`,
	`package vcompare 1.2 1.10`, `package vsatisfies 1.5 1.2-2`, `package vsatisfies 2.5 1.2`, `package vsatisfies 1.5 1.2-1.4`,
	`package require nosuch`, `package provide foo 1.0; package require foo 1.0`,
	`after 5 {set ::x 1}; vwait ::x; set ::x`, `set r {}; after 10 {lappend ::r a}; after 5 {lappend ::r b}; after 20; set r`,
	`after idle {set ::z 1}; update idletasks; set ::z`,
	`set id [after 100 {set ::q 1}]; after cancel $id; after info`,
	`string match a*a*a*a*b aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa`,
}

func TestMiscAgainstTclsh(t *testing.T) {
	if _, err := exec.LookPath("tclsh"); err != nil {
		t.Skip("tclsh not installed")
	}
	for _, s := range miscScripts {
		want := tclsh(t, s)
		if got := run(s); got != want {
			t.Errorf("%s\n   ours:  %q\n   tclsh: %q", s, got, want)
		}
	}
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
